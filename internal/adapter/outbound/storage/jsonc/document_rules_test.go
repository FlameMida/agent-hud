package jsonc

import (
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/tailscale/hujson"
)

// Below: the comment rules of wire (SetTopLevelObject), restore (SetTopLevelValue) and unwire
// (DeleteTopLevelKey), stated as tests.
//
// The rules, in full:
//
//   - Wire and restore never delete a comment. An end-of-line comment of the last member stays on
//     that member's line; a comment an empty object keeps on the line of its opening brace stays
//     on that line. A restore that finds the entry swaps only its value and leaves the comments in
//     front of it exactly as the current document has them; one that appends the entry carries
//     only the comment lines of the backed-up member's own (both pinned in document_test.go).
//   - Unwire returns the user's document byte for byte. A removed member takes with it the block
//     that introduces it, the blank line in front of it and what is written on its own line (its
//     end-of-line comment, a comment it keeps behind its comma). Every other comment stays,
//     a block comment written behind the comma of the setting in front included. What is left
//     behind keeps the document's layout: the next setting starts where the removed one did, the
//     spaces at the end of its line stay, and so do the lines in front of a trailing comma that is
//     written on a line of its own, the comma with them (document_removal_test.go).
//   - A document written with a trailing comma keeps it for as long as agent-hud's entry is in.
//   - Known layout changes, none of which touches a comment: a document that does not end with a
//     line break gets one; a compact one-line document gains the line breaks the entry needs; a
//     comment between a value and its trailing comma gets the comma in front of it; a block
//     comment on the brace line of an object that is empty again gets one space behind it when
//     its closing brace is not indented (an indented brace keeps its line); the space between the
//     last member and the closing brace goes when wire splits that line.
//   - A document may end inside a line comment: it is read as the same document with a line
//     break behind the comment.

// wireOp is one way agent-hud puts its entry into a document.
type wireOp struct {
	name string
	wire func(doc []byte) ([]byte, error)
}

var wireOps = []wireOp{
	{"wire", func(doc []byte) ([]byte, error) {
		return SetTopLevelObject(doc, "statusLine", copilotStatusLineValue)
	}},
	{"restore with a lead comment", func(doc []byte) ([]byte, error) {
		return SetTopLevelValue(doc, "statusLine", []byte(carriedStatusLine), carriedLead)
	}},
	{"restore with a layout-only lead", func(doc []byte) ([]byte, error) {
		return SetTopLevelValue(doc, "statusLine", []byte(carriedStatusLine), "\n  ")
	}},
}

// layout is a piece of a document, written with "\n", together with what unwire turns it into
// once agent-hud's entry was appended right behind it: the piece itself, unless it carries one of
// the known layout changes.
type layout struct {
	in, want string
}

func exact(s string) layout { return layout{s, s} }

// nl joins lines and ends the last one.
func nl(lines ...string) string { return strings.Join(lines, "\n") + "\n" }

// corpusDoc is a document that agent-hud's entry is wired into and unwired out of again. want is
// the document unwire must return.
type corpusDoc struct {
	name string
	in   string
	want string
}

// The dimensions of the corpus; every combination of them is a document:
// prologue + "{" + braceComment + "\n" + members + tail + "}\n", or, for an object without
// members, prologue + "{" + emptyBody + "}\n".
//
// A trailing comma comes back: it moves to the appended member and back. The only exception is a
// comment written between a value and its trailing comma: hujson keeps such a comma as a flag on
// the member and writes it after that comment, so unwire leaves it in front of the first comment
// rather than on a line of its own. Everything else is returned byte for byte.
var (
	corpusPrologues = []layout{
		exact(""), exact("// file header\n"), exact("/* file header */\n"),
	}
	corpusBraceComments = []layout{
		exact(""), exact(" /* file note */"), exact(" // file note"),
		// A block and a line comment on the brace line: the next member has to start on the
		// line after the line comment, or the comment would run over it.
		exact(" /* a */ // b\n"),
	}
	corpusMembers = []layout{
		exact(nl(`  "a": 1`)),
		exact(nl(`  "a": 1 // keep`)),
		exact(nl(`  "a": 1 /* keep */`)),
		exact(nl(`  "a": 1,`, ``, `  // lead b`, `  "b": 2`)),
		exact(nl(`  "a": 1, // b`, `  "b": 2 /* tail */`)),
		exact(nl(`  // lead a`, `  "a": 1 // eol`, `  // footer`)),
		exact(nl(`  "a": 1 // keep`, ``, `  // footer`)),
		exact(nl(`  "a": 1 /* keep */`, ``, `  /* footer */`)),
		exact(nl(`  // lead a`, `  "a": 1 /* c */,`, ``, `  "b": 2 // eol`, `  // footer`)),
		exact(nl(`  "a": 1 // keep with /* block */ inside`)),
		exact(nl(`  "a": 1 /* multi`, `line */`)),
		exact(nl(`  "a": 1,`, `  /* between */`, `  "b": 2`)),
		exact(nl(`  "a": 1 // keep`, ``, ``)),
		exact(nl(`  "a": 1, // c`, `  "b": 2, // d`, `  "c": 3`)),
		exact(nl("\t" + `"a": 1`)),
		exact(nl(`  "a": 1, // b`, `  "b": 2,`, `  "a": 3`)),
		exact(nl(`  "a": 1, /* same line */`, `  "b": 2`)),
		exact(nl(`  "a": 1,`, ``, `  "b": 2`)),
		exact(nl(`  "a": 1 // eol`, `  /* footer */`)),
		exact(nl(`  "a": 1 /* eol */`, `  // footer`)),
		exact(nl(`  "a": 1 /* eol */  // two on one line`)),
		exact(nl(`  "a": 1, // c`, ``, `  // lead d`, `  "d": 2`)),
		exact(nl(`  "a": 1,`, "\t"+`// tab comment`, `  "b": 2`)),
		exact(nl(`  "a": 1 /* c */, // keep`, `  "b": 2`)),
		// A trailing comma stays: it moves to the appended member and back to the member that is
		// last when that one is removed again.
		exact(nl(`  "a": 1,`)),
		exact(nl(`  "a": 1 /* c */,`)),
		exact(nl(`  "a": 1, // eol`)),
		exact(nl(`  "a": 1 // eol,`)),
		exact(nl(`  "a": 1,` + "\t" + `// tab comment`)),
		exact(nl(`  "a": 1, // keep`)),
		// A comma on a line of its own: the line comments in front of it are the member's own, the
		// one behind it is the last line of the document. All of them come back where they were.
		exact(nl(`  "a": 1`, `, // keep`)),
		exact(nl(`  "a": 1`, ``, `, // keep`)),
		exact(nl(`  "a": 1 // c`, `, // keep`)),
		exact(nl(`  "a": 1 // c`, `, /* keep */`)),
		exact(nl(`  "a": 1 // c`, `, /* multi`, `line */`)),
		exact(nl(`  "a": 1 // c`, `, /* multi`, `line */ // keep`)),
		// The one exception: a comment between the value and its trailing comma. hujson cannot
		// tell the two comments apart once they sit behind the same value, so the comma comes to
		// stand in front of the first. The comment stays, and a second round trip changes nothing.
		{nl(`  "a": 1 /* c */, // keep`), nl(`  "a": 1, /* c */ // keep`)},
		{nl(`  "a": 1 /* c */,// keep`), nl(`  "a": 1, /* c */ // keep`)},
		{nl(`  "a": 1 /* c */, // keep`, ``, `  // footer`), nl(`  "a": 1, /* c */ // keep`, ``, `  // footer`)},
	}
	corpusTails = []layout{
		exact(""), exact("  // footer\n"), exact("  /* footer */\n"), exact("  // one\n  // two\n\n"), exact("\n"),
		exact(" "), exact("  // footer\n\n"), exact("  /* f1 */  // f2\n"), exact("  // footer\n\n\n"), exact("\t\n"),
		exact("  /* multi\n  tail */\n"), exact("\n  // after blank\n"), exact("  // footer\n  /* second */\n\n"),
	}
	// What an object without members keeps between its braces.
	corpusEmptyBodies = []layout{
		// A compact empty object gains the line break the entry needed.
		{"", "\n"},
		// The brace note returns in front of the closing brace with one space behind it.
		{" /* file note */", " /* file note */ "},
		{" /* file note */\n", " /* file note */ "},
		exact(" /* file note */ "),
		{" /* a */ /* b */", " /* a */ /* b */ "},
		// A line comment keeps the line break that ends it, as the parser requires.
		exact(" // file note\n"),
		exact(" /* a */ // b\n"),
		exact("\n  // note\n"),
		exact(" // note\n  // more\n"),
		exact(" /* file note */\n  // more\n"),
		exact("\n\n  // note\n\n"),
	}
)

// corpusDocs enumerates every combination of the corpus parts, LF and CRLF, with and without a
// BOM.
func corpusDocs() []corpusDoc {
	var docs []corpusDoc
	add := func(name string, pieces ...layout) {
		var in, want strings.Builder
		for _, pc := range pieces {
			in.WriteString(pc.in)
			want.WriteString(pc.want)
		}
		for _, eol := range []string{"\n", "\r\n"} {
			doc, wantDoc := in.String(), want.String()
			suffix := " LF"
			if eol == "\r\n" {
				doc, wantDoc = withCRLF(doc), withCRLF(wantDoc)
				suffix = " CRLF"
			}
			for _, bom := range []string{"", "\xef\xbb\xbf"} {
				label := name + suffix
				if bom != "" {
					label += " BOM"
				}
				docs = append(docs, corpusDoc{label, bom + doc, bom + wantDoc})
			}
		}
	}
	for _, p := range corpusPrologues {
		for _, b := range corpusBraceComments {
			for _, m := range corpusMembers {
				for _, tl := range corpusTails {
					add(fmt.Sprintf("prologue %q brace %q members %q tail %q", p.in, b.in, m.in, tl.in),
						p, exact("{"), b, exact("\n"), m, tl, exact("}\n"))
				}
			}
			for _, e := range corpusEmptyBodies {
				add(fmt.Sprintf("prologue %q empty body %q", p.in, e.in), p, exact("{"), e, exact("}\n"))
			}
		}
	}
	return docs
}

// TestWireUnwireRoundTripCorpus: whatever a user's document looks like, agent-hud's entry goes in
// without the document losing a comment or a byte of layout, and comes out without a trace. The
// only differences allowed are the known layout changes, spelled out next to the corpus parts.
func TestWireUnwireRoundTripCorpus(t *testing.T) {
	docs := corpusDocs()
	if len(docs) < 13000 {
		t.Fatalf("corpus shrank to %d documents; a layout dimension was lost", len(docs))
	}
	for _, op := range wireOps {
		for _, d := range docs {
			wired, err := op.wire([]byte(d.in))
			if err != nil {
				t.Fatalf("%s / %s: %v", op.name, d.name, err)
			}
			if _, err := StandardizeToJSON(wired); err != nil {
				t.Fatalf("%s / %s: wired document does not parse: %v\n in:   %q\n wired: %q", op.name, d.name, err, d.in, wired)
			}
			if eolOf(d.in) == "\r\n" && strings.Count(string(wired), "\n") != strings.Count(string(wired), "\r\n") {
				t.Errorf("%s / %s: wired CRLF document mixes line endings:\n%q", op.name, d.name, wired)
			}
			if hasTrailingComma(d.in) && !hasTrailingComma(string(wired)) {
				t.Errorf("%s / %s: the document's trailing comma is gone while the entry is in\n in:    %q\n wired: %q", op.name, d.name, d.in, wired)
			}
			back, err := DeleteTopLevelKey(wired, "statusLine")
			if err != nil {
				t.Fatalf("%s / %s: unwire: %v", op.name, d.name, err)
			}
			if _, err := StandardizeToJSON(back); err != nil {
				t.Fatalf("%s / %s: unwired document does not parse: %v\n in:    %q\n wired: %q\n back:  %q", op.name, d.name, err, d.in, wired, back)
			}
			if string(back) == d.want {
				continue
			}
			// Report each layout once: no prologue, LF, no BOM. The same layout with another
			// prologue or byte mark fails in the same way.
			if strings.HasPrefix(d.name, "prologue \"\" ") && strings.HasSuffix(d.name, " LF") {
				t.Errorf("%s / %s: wire -> unwire is not what the rules say\n in:   %q\nwant: %q\ngot:  %q", op.name, d.name, d.in, d.want, back)
			}
		}
	}
}

// TestWireUnwireSettlesAfterOneRoundTrip: where a round trip is allowed to change the layout, the
// changed document is a fixed point. Wiring and unwiring again leaves it as it is; the difference
// never grows with use.
func TestWireUnwireSettlesAfterOneRoundTrip(t *testing.T) {
	settled, changed := 0, 0
	for _, d := range corpusDocs() {
		if d.in != d.want {
			changed++
		}
	}
	if changed == 0 {
		t.Fatal("no corpus document needs settling; the known layout changes are gone and this test with them")
	}
	for _, op := range wireOps {
		for _, d := range corpusDocs() {
			wired, err := op.wire([]byte(d.in))
			if err != nil {
				t.Fatalf("%s / %s: %v", op.name, d.name, err)
			}
			back, err := DeleteTopLevelKey(wired, "statusLine")
			if err != nil {
				t.Fatalf("%s / %s: unwire: %v", op.name, d.name, err)
			}
			if string(back) != d.want {
				t.Fatalf("%s / %s: first round trip is off\n in:   %q\nwant: %q\ngot:  %q", op.name, d.name, d.in, d.want, back)
			}
			if string(back) == d.in {
				continue
			}
			settled++
			again, err := op.wire(back)
			if err != nil {
				t.Fatalf("%s / %s: second wire: %v\n doc: %q", op.name, d.name, err, back)
			}
			twice, err := DeleteTopLevelKey(again, "statusLine")
			if err != nil {
				t.Fatalf("%s / %s: second unwire: %v\n doc: %q", op.name, d.name, err, back)
			}
			if string(twice) != string(back) {
				t.Errorf("%s / %s: a second round trip changed the document again\n first: %q\nagain: %q", op.name, d.name, back, twice)
			}
		}
	}
	if settled != changed*len(wireOps) {
		t.Fatalf("%d documents settled, %d were expected to", settled, changed*len(wireOps))
	}
}

// TestWireTwiceIsStable: a document that comes back unchanged from a round trip must take the same
// entry the second time, byte for byte. The corpus above is written one member per line; these
// documents put the last comment on the line of the value or of the closing brace, where unwire has
// a choice between leaving the comment with the member and handing it to the object's tail. Both
// print the same bytes once, but only the first is the shape the parser produces, and it is the
// one a second wire relies on to put the comma where it was.
func TestWireTwiceIsStable(t *testing.T) {
	for _, doc := range []string{
		`{"a": 1 /* c */}`,
		"{\"a\": 1 /* c */}\n",
		`{"a": 1 /* c */ }`,
		`{ "a": 1 /* c */}`,
		`{"a": 1}`,
		`{ "a": 1 }`,
		`{"a": 1 // c` + "\n" + `}`,
		"{ /* note */ \"a\": 1 /* c */ }",
		"{ /* note */ \"a\": 1 /* c */\n}",
		"{\n  \"a\": 1 /* c */\n}",
		"{\n  \"a\": 1 /* c */}",
		"{\n  \"a\": 1 /* c */ }",
		"{\n  \"a\": 1 /* c */\n\n}",
	} {
		for _, op := range wireOps {
			wired, err := op.wire([]byte(doc))
			if err != nil {
				t.Fatalf("%s / %q: wire: %v", op.name, doc, err)
			}
			back, err := DeleteTopLevelKey(wired, "statusLine")
			if err != nil {
				t.Fatalf("%s / %q: unwire: %v", op.name, doc, err)
			}
			again, err := op.wire(back)
			if err != nil {
				t.Fatalf("%s / %q: second wire: %v\n doc: %q", op.name, doc, err, back)
			}
			twice, err := DeleteTopLevelKey(again, "statusLine")
			if err != nil {
				t.Fatalf("%s / %q: second unwire: %v\n doc: %q", op.name, doc, err, back)
			}
			if string(twice) != string(back) {
				t.Errorf("%s / %q: a second round trip changed the document\n in:    %q\nfirst: %q\nagain: %q", op.name, doc, doc, back, twice)
			}
			if string(back) == doc && string(again) != string(wired) {
				t.Errorf("%s / %q: the document came back unchanged, but the second wire differs\nfirst: %q\nagain: %q", op.name, doc, wired, again)
			}
		}
	}
}

// hasTrailingComma reports whether the last member of doc's root object is followed by a comma,
// which hujson spells as a non-nil AfterExtra on that member. A byte-order mark is ignored.
func hasTrailingComma(doc string) bool {
	v, err := hujson.Parse([]byte(strings.TrimPrefix(doc, "\xef\xbb\xbf")))
	if err != nil {
		return false
	}
	obj, ok := v.Value.(*hujson.Object)
	return ok && len(obj.Members) > 0 && obj.Members[len(obj.Members)-1].Value.AfterExtra != nil
}

// TestWireKeepsTheTrailingComma: a document written with a trailing comma keeps it for as long as
// agent-hud's entry is in. The comma moves behind the entry, wherever it was written: behind the
// last member, behind its comment, or on a line of its own. Without this the entry came last
// without a comma, and the style of the document changed for as long as it was wired.
func TestWireKeepsTheTrailingComma(t *testing.T) {
	const entry = "  \"statusLine\": " + copilotStatusLineText + ",\n}\n"
	// back is the document unwire returns: the input, except for the row with the documented
	// layout change.
	for _, tc := range []struct{ name, in, want, back string }{
		{"comma behind the last member", "{\n  \"a\": 1,\n}\n", "{\n  \"a\": 1,\n" + entry, ""},
		{"comma behind a block comment", "{\n  \"a\": 1 /* c */,\n}\n", "{\n  \"a\": 1 /* c */,\n" + entry, ""},
		{"comma behind an end-of-line comment", "{\n  \"a\": 1, // eol\n}\n", "{\n  \"a\": 1 // eol\n,\n" + entry, ""},
		{"comma on a line of its own", "{\n  \"a\": 1\n,\n}\n", "{\n  \"a\": 1\n,\n" + entry, ""},
		// A comment between the value and its comma is the documented exception: the comma comes
		// to stand in front of the comments, in the wired document and in the one unwire returns.
		// It is still there, and a second round trip changes nothing more.
		{"comma behind two comments", "{\n  \"a\": 1 /* c */, // eol\n}\n", "{\n  \"a\": 1 /* c */ // eol\n,\n" + entry, "{\n  \"a\": 1, /* c */ // eol\n}\n"},
	} {
		if tc.back == "" {
			tc.back = tc.in
		}
		wired, err := SetTopLevelObject([]byte(tc.in), "statusLine", copilotStatusLineValue)
		if err != nil {
			t.Fatalf("%s: wire: %v", tc.name, err)
		}
		assertEq(t, tc.name+": wire", wired, tc.want)
		assertParses(t, wired)
		back := mustDelete(t, string(wired), "statusLine")
		if !hasTrailingComma(string(back)) {
			t.Errorf("%s: unwire dropped the trailing comma:\n%q", tc.name, back)
		}
		// And it is where it was, on the line it was: the document comes back byte for byte.
		assertEq(t, tc.name+": unwire", back, tc.back)
		// The restore path appends the same way.
		wired, err = SetTopLevelValue([]byte(tc.in), "statusLine", []byte(carriedStatusLine), carriedLead)
		if err != nil {
			t.Fatalf("%s: restore: %v", tc.name, err)
		}
		if !hasTrailingComma(string(wired)) {
			t.Errorf("%s: restore dropped the trailing comma:\n%q", tc.name, wired)
		}
		back = mustDelete(t, string(wired), "statusLine")
		if !hasTrailingComma(string(back)) {
			t.Errorf("%s: restore -> unwire dropped the trailing comma:\n%q", tc.name, back)
		}
		assertEq(t, tc.name+": restore -> unwire", back, tc.back)
	}

	// A comma inside a line comment is text, not a separator: the document has no trailing comma
	// and does not get one.
	const commented = "{\n  \"a\": 1 // eol,\n}\n"
	for _, op := range wireOps {
		wired, err := op.wire([]byte(commented))
		if err != nil {
			t.Fatalf("%s: %v", op.name, err)
		}
		if hasTrailingComma(string(wired)) {
			t.Errorf("%s: a comma inside a line comment was taken for the document's:\n%q", op.name, wired)
		}
		back := mustDelete(t, string(wired), "statusLine")
		assertEq(t, op.name+": unwire", back, commented)
	}
}

// TestWireKeepsTwoCommentsBehindOneValueApart: a block comment in front of the trailing comma and
// a line comment behind it both end up behind the value while the entry is in. They are written as
// two comments, with whitespace between them, whether or not the document had some there.
func TestWireKeepsTwoCommentsBehindOneValueApart(t *testing.T) {
	apart := regexp.MustCompile(`\*/[ \t]+// keep`)
	for _, in := range []string{
		"{\n  \"a\": 1 /* c */, // keep\n}\n",
		"{\n  \"a\": 1 /* c */,// keep\n}\n",
		"{\n  \"a\": 1 /* c */ ,\t// keep\n}\n",
	} {
		for _, op := range wireOps {
			wired, err := op.wire([]byte(in))
			if err != nil {
				t.Fatalf("%s / %q: %v", op.name, in, err)
			}
			if !apart.Match(wired) {
				t.Errorf("%s / %q: the two comments are not written apart:\n%q", op.name, in, wired)
			}
		}
	}
}

// eolOf reports the line ending a document is written with.
func eolOf(doc string) string {
	if strings.Contains(doc, "\r\n") {
		return "\r\n"
	}
	return "\n"
}

// TestWireNeverLosesComment: the stronger half of the round trip, checked on its own. Whatever
// unwire does, the document agent-hud writes must still hold every comment the user wrote.
func TestWireNeverLosesComment(t *testing.T) {
	for _, d := range corpusDocs() {
		for _, want := range []string{"// keep", "/* keep */", "// lead", "// footer", "// eol", "file note", "file header", "/* c */"} {
			in := strings.Count(d.in, want)
			if in == 0 {
				continue
			}
			for _, op := range wireOps {
				wired, err := op.wire([]byte(d.in))
				if err != nil {
					t.Fatalf("%s / %s: %v", op.name, d.name, err)
				}
				if got := strings.Count(string(wired), want); got < in {
					t.Errorf("%s / %s: wired document holds %d x %q, the input had %d\n in:    %q\n wired: %q", op.name, d.name, got, want, in, d.in, wired)
				}
			}
		}
	}
}

// TestStoreEditsRoundTripCorpus: `config set`, `config unset` and a Config Studio save edit
// through setPointerLossless and removePointer, the same functions wire and unwire use, with one
// difference: every command re-reads the file. On the same corpus as the wire round trip, several
// settings added one after the other and removed in either order leave the document as the rules
// say, and every document in between parses.
//
// Every variant of every layout is compared byte for byte: LF and CRLF, each with and without a
// byte-order mark. A mismatch is reported once per layout; one in a variant whose base variant
// (LF, no BOM) passes is reported on its own, since it points at the line endings or the byte mark
// rather than at the layout.
func TestStoreEditsRoundTripCorpus(t *testing.T) {
	// The settings added, in the order `config set` sorts them: two at the top, one in an object
	// that does not exist yet, and an array inside that object. The pointers are JSON pointers, the
	// form ValidateAndCoerceSet hands the Store (a dotted "layout.rows" would be a top-level member
	// of that literal name, and never reached an object).
	added := []struct {
		ptr string
		val any
	}{
		{"/hudLocale", "inherit"},
		{"/layout/horizontalPadding", 2},
		{"/locale", "ja"},
		{"/layout/rows", []map[string]any{{"left": []string{"git", "quota"}}}},
	}
	orders := [][]int{{0}, {0, 1}, {1, 0}, {0, 1, 2}, {2, 1, 0}, {1, 2, 0}}
	// What does not match, by layout: the base variant's mismatch (reported at once) and the
	// first mismatch in another variant.
	baseBad := map[string]bool{}
	variantBad := map[string]string{}
	mixed := map[int]bool{}
	for _, d := range corpusDocs() {
		// The config Store reads its file with hujson directly and does not take a byte-order mark;
		// the wire editors strip one themselves (TestJSONCHelpersTolerateBOM). So the byte mark is
		// left off the expectation as well.
		wired := strings.TrimPrefix(d.in, "\xef\xbb\xbf")
		want := strings.TrimPrefix(d.want, "\xef\xbb\xbf")
		base := strings.HasSuffix(d.name, " LF")
		for n := 1; n <= len(added); n++ {
			doc, err := hujson.Parse([]byte(wired))
			if err != nil {
				t.Fatalf("%s: parse: %v\n%q", d.name, err, wired)
			}
			if err := setPointerLossless(&doc, added[n-1].ptr, added[n-1].val); err != nil {
				t.Fatalf("%s: set %s: %v", d.name, added[n-1].ptr, err)
			}
			if hasTrailingComma(d.in) && !hasTrailingComma(string(doc.Pack())) {
				t.Errorf("%s / %d settings: the document's trailing comma is gone after set:\n%q", d.name, n, doc.Pack())
			}
			wired = string(doc.Pack())
			if _, err := StandardizeToJSON([]byte(wired)); err != nil {
				t.Fatalf("%s / %d settings: document does not parse after set: %v\n%q", d.name, n, err, wired)
			}
			if eolOf(d.in) == "\r\n" && strings.Count(wired, "\n") != strings.Count(wired, "\r\n") && !mixed[n] {
				// One report is enough: every CRLF layout fails in the same way.
				mixed[n] = true
				t.Errorf("%s / %d settings: a CRLF document mixes line endings after set:\n%q", d.name, n, wired)
			}
			for _, want := range []string{"// keep", "/* keep */", "// lead", "// footer", "file note"} {
				if in := strings.Count(d.in, want); in > 0 && strings.Count(wired, want) < in {
					t.Errorf("%s / %d settings: set lost %q\n in:    %q\n wired: %q", d.name, n, want, d.in, wired)
				}
			}

			for _, order := range orders {
				if len(order) != n {
					continue
				}
				cur := wired
				for k, i := range order {
					doc, err := hujson.Parse([]byte(cur))
					if err != nil {
						t.Fatalf("%s / %d settings: parse: %v\n%q", d.name, n, err, cur)
					}
					removed, err := removePointer(&doc, added[i].ptr)
					if err != nil {
						t.Fatalf("%s / %d settings / order %v: unset %s: %v", d.name, n, order, added[i].ptr, err)
					}
					if !removed {
						t.Fatalf("%s / %d settings / order %v: unset %s removed nothing", d.name, n, order, added[i].ptr)
					}
					cur = string(doc.Pack())
					if k == len(order)-1 {
						continue
					}
					if _, err := StandardizeToJSON([]byte(cur)); err != nil {
						t.Fatalf("%s / %d settings / order %v: document does not parse after the first unset: %v\n%q", d.name, n, order, err, cur)
					}
				}
				if cur == want {
					continue
				}
				layout := strings.TrimSuffix(strings.TrimSuffix(d.name, " BOM"), " CRLF")
				key := fmt.Sprintf("%s / %d settings / order %v", layout, n, order)
				if base {
					// Report each layout once: no prologue, LF, no BOM.
					baseBad[key] = true
					if strings.HasPrefix(d.name, "prologue \"\" ") {
						t.Errorf("%s: set -> unset is not what the rules say\n in:   %q\nwant: %q\ngot:  %q", key, d.in, d.want, cur)
					}
				} else if !baseBad[key] && variantBad[key] == "" {
					variantBad[key] = fmt.Sprintf("%s / %d settings / order %v (%s):\n in:   %q\nwant: %q\ngot:  %q", layout, n, order, d.name[len(layout):], d.in, d.want, cur)
				}
			}
		}
	}
	for _, key := range variantBad {
		if !baseBad[key] {
			t.Errorf("set -> unset is not what the rules say in a variant whose base variant passes (line endings or byte order mark):\n%s", key)
		}
	}
	if len(baseBad) > 0 || len(variantBad) > 0 {
		t.Logf("%d layout(s) fail in their base variant, %d in another variant", len(baseBad), len(variantBad))
	}
}

// TestBraceLineCommentStaysWithTheObject: a comment written right behind '{' introduces the
// object, not the member that happens to be first. With no member to describe it sits in the
// object's tail, where the first append used to print it behind agent-hud's entry, on that
// entry's line: it labeled the entry, and unwire took it along. It is now written in front of the
// first member, on the brace line, and goes back in front of the closing brace when the last
// member is removed. A line comment must stay ended by a line break, or it would swallow the
// brace: `{ // note\n}` used to come back as `{ // note }`, which no longer parses.
func TestBraceLineCommentStaysWithTheObject(t *testing.T) {
	const statusLine = `  "statusLine": ` + copilotStatusLineText + "\n"
	const restored = `  // old lead` + "\n" + `  "statusLine": ` + carriedStatusLine + "\n"
	cases := []struct {
		name, in, wired, unwired string
	}{
		{
			name:    "block comment",
			in:      "{ /* file note */ }\n",
			wired:   "{ /* file note */\n" + statusLine + "}\n",
			unwired: "{ /* file note */ }\n",
		},
		{
			name:    "two block comments",
			in:      "{ /* a */ /* b */ }\n",
			wired:   "{ /* a */ /* b */\n" + statusLine + "}\n",
			unwired: "{ /* a */ /* b */ }\n",
		},
		{
			name:    "line comment",
			in:      "{ // note\n}\n",
			wired:   "{ // note\n" + statusLine + "}\n",
			unwired: "{ // note\n}\n",
		},
		{
			// A block comment in front of the line comment: both belong to the brace line, and
			// the entry starts behind both, on the next line.
			name:    "block comment and line comment",
			in:      "{ /* a */ // b\n}\n",
			wired:   "{ /* a */ // b\n" + statusLine + "}\n",
			unwired: "{ /* a */ // b\n}\n",
		},
		{
			name:    "line comment, more comment lines follow",
			in:      "{ // note\n  // more\n}\n",
			wired:   "{ // note\n" + statusLine + "  // more\n}\n",
			unwired: "{ // note\n  // more\n}\n",
		},
		{
			name:    "block comment, more comment lines follow",
			in:      "{ /* note */\n  // more\n}\n",
			wired:   "{ /* note */\n" + statusLine + "  // more\n}\n",
			unwired: "{ /* note */\n  // more\n}\n",
		},
		{
			// A comment on its own line inside the braces is a tail comment, the shape the
			// parser keeps natively: it follows the entry and comes back unchanged.
			name:    "comment on its own line only",
			in:      "{\n  // own line\n}\n",
			wired:   "{\n" + statusLine + "  // own line\n}\n",
			unwired: "{\n  // own line\n}\n",
		},
		{
			// The closing brace moved up to the comment's line: one space now separates them.
			name:    "block comment with the brace on the next line",
			in:      "{ /* note */\n}\n",
			wired:   "{ /* note */\n" + statusLine + "}\n",
			unwired: "{ /* note */ }\n",
		},
	}
	for _, tc := range cases {
		wired, err := SetTopLevelObject([]byte(tc.in), "statusLine", copilotStatusLineValue)
		if err != nil {
			t.Fatalf("%s: SetTopLevelObject: %v", tc.name, err)
		}
		assertEq(t, tc.name+": wire", wired, tc.wired)
		assertParses(t, wired)
		back := mustDelete(t, string(wired), "statusLine")
		assertEq(t, tc.name+": unwire", back, tc.unwired)
		assertParses(t, back)

		// A comment in front of the brace is the document's, and is not touched at all.
		withHeader := "// file header\n" + tc.in
		wired, err = SetTopLevelObject([]byte(withHeader), "statusLine", copilotStatusLineValue)
		if err != nil {
			t.Fatalf("%s: SetTopLevelObject: %v", tc.name, err)
		}
		assertEq(t, tc.name+": wire behind a header", wired, "// file header\n"+tc.wired)
		back = mustDelete(t, string(wired), "statusLine")
		assertEq(t, tc.name+": unwire behind a header", back, "// file header\n"+tc.unwired)

		// The restore path appends the same way.
		wired, err = SetTopLevelValue([]byte(tc.in), "statusLine", []byte(carriedStatusLine), carriedLead)
		if err != nil {
			t.Fatalf("%s: SetTopLevelValue: %v", tc.name, err)
		}
		assertEq(t, tc.name+": restore", wired, strings.Replace(tc.wired, statusLine, restored, 1))
		assertParses(t, wired)
		back = mustDelete(t, string(wired), "statusLine")
		assertEq(t, tc.name+": restore -> unwire", back, tc.unwired)
		assertParses(t, back)

		// A BOM in front of it all survives both edits.
		wired, err = SetTopLevelObject([]byte("\xef\xbb\xbf"+tc.in), "statusLine", copilotStatusLineValue)
		if err != nil {
			t.Fatalf("%s: SetTopLevelObject: %v", tc.name, err)
		}
		assertEq(t, tc.name+": wire with BOM", wired, "\xef\xbb\xbf"+tc.wired)
		back = mustDelete(t, string(wired), "statusLine")
		assertEq(t, tc.name+": unwire with BOM", back, "\xef\xbb\xbf"+tc.unwired)
	}

	// CRLF: a line comment on the brace line is ended by one "\r\n" again, not by "\r\r\n", and
	// the document keeps a single kind of line break.
	for _, in := range []string{
		"{ /* file note */ }\r\n",
		"{ /* a */ /* b */ }\r\n",
		"{ // note\r\n}\r\n",
		"{ // note\r\n  // more\r\n}\r\n",
	} {
		wired, err := SetTopLevelObject([]byte(in), "statusLine", copilotStatusLineValue)
		if err != nil {
			t.Fatalf("SetTopLevelObject(%q): %v", in, err)
		}
		if n, cr := strings.Count(string(wired), "\n"), strings.Count(string(wired), "\r\n"); n != cr {
			t.Errorf("wired CRLF document mixes line endings:\n%q", wired)
		}
		back := mustDelete(t, string(wired), "statusLine")
		assertEq(t, "CRLF wire -> unwire", back, in)
		assertParses(t, back)
	}

	// With a member in front of it the note stays where it is, on the brace line.
	const withMember = "{ /* file note */\n  \"a\": 1\n}\n"
	wired, err := SetTopLevelObject([]byte(withMember), "statusLine", copilotStatusLineValue)
	if err != nil {
		t.Fatalf("SetTopLevelObject: %v", err)
	}
	assertEq(t, "wire behind a member", wired, "{ /* file note */\n  \"a\": 1,\n"+statusLine+"}\n")
	back := mustDelete(t, string(wired), "statusLine")
	assertEq(t, "unwire behind a member", back, withMember)

	// When agent-hud's entry is the first member, the note is handed on to whichever member is
	// first afterwards, so it never travels with a removed entry.
	for _, tc := range []struct{ name, in, want string }{
		{"next member", "{ /* file note */\n  \"statusLine\": 1,\n  \"a\": 1\n}\n", "{ /* file note */\n  \"a\": 1\n}\n"},
		{"next member with its own lead", "{ /* file note */\n  \"statusLine\": 1,\n  // lead a\n  \"a\": 1\n}\n", "{ /* file note */\n  // lead a\n  \"a\": 1\n}\n"},
		{"entry with its own lead", "{ // note\n  // agent-hud\n  \"statusLine\": 1,\n  \"a\": 1 /* keep */\n}\n", "{ // note\n  \"a\": 1 /* keep */\n}\n"},
		{"only member", "{ /* file note */\n  // agent-hud\n  \"statusLine\": 1\n  // footer\n}\n", "{ /* file note */\n  // footer\n}\n"},
		// In front of the member that is first afterwards, not of the one that is last.
		{"two members behind the entry", "{ /* file note */\n  \"statusLine\": 1,\n  \"a\": 1,\n  \"b\": 2\n}\n", "{ /* file note */\n  \"a\": 1,\n  \"b\": 2\n}\n"},
		// Back in front of the closing brace. A comment written behind the only member, on its
		// line, is that member's and goes with it, like the line comment in the last row.
		{"only member, a block comment behind it", "{ /* a */ \"statusLine\": 1/* c */ }\n", "{ /* a */ }\n"},
		// A line comment is ended before what is left in front of the brace, or it would swallow it.
		{"line comment, a block comment behind the only member", "{ // note\n  \"statusLine\": 1 /* c */ }", "{ // note\n}\n"},
		{"line comment, a line comment behind the only member", "{ // note\n  \"statusLine\": 1 // mine\n}", "{ // note\n}\n"},
	} {
		out := mustDelete(t, tc.in, "statusLine")
		assertEq(t, "note handed on: "+tc.name, out, tc.want)
		assertParses(t, out)
	}
}

// TestDeleteTopLevelKeyRemovalRules states what unwire takes along and what it leaves. hujson's
// own "remove" hands a removed member every comment up to the first blank line that follows it,
// which took the next member's comments and the object's footer along. agent-hud gives it the
// removed member's own line only; everything else is put back.
func TestDeleteTopLevelKeyRemovalRules(t *testing.T) {
	cases := []struct {
		name, in, want string
	}{
		{
			name: "the block that introduces the member goes with it",
			in:   "{\n  \"a\": 1,\n  // agent-hud\n  \"statusLine\": 2,\n  \"b\": 2\n}\n",
			want: "{\n  \"a\": 1,\n  \"b\": 2\n}\n",
		},
		{
			name: "a blank line in front of the member goes with it",
			in:   "{\n  \"a\": 1,\n\n  // agent-hud\n  \"statusLine\": 2,\n  \"b\": 2\n}\n",
			want: "{\n  \"a\": 1,\n  \"b\": 2\n}\n",
		},
		{
			name: "the next member's own leading comment stays",
			in:   "{\n  \"statusLine\": 1,\n  // lead b\n  \"b\": 2\n}\n",
			want: "{\n  // lead b\n  \"b\": 2\n}\n",
		},
		{
			name: "a comment written on the removed member's line goes with it",
			in:   "{\n  \"a\": 1,\n  \"statusLine\": 2, // b's description\n  \"b\": 2\n}\n",
			want: "{\n  \"a\": 1,\n  \"b\": 2\n}\n",
		},
		{
			name: "a comment after the removed member, in front of a blank line, stays",
			in:   "{\n  \"statusLine\": 1,\n  // written under statusLine\n\n  // lead b\n  \"b\": 2\n}\n",
			want: "{\n  // written under statusLine\n\n  // lead b\n  \"b\": 2\n}\n",
		},
		{
			name: "a footer after a last member that has a lead of its own stays",
			in:   "{\n  // lead\n  \"statusLine\": 1\n  // footer\n}\n",
			want: "{\n  // footer\n}\n",
		},
		{
			// hujson dropped both footer lines here: they follow the last member without a
			// blank line in between, which made them "trailing comments" of that member.
			name: "footer comment lines in front of a blank line stay",
			in:   "{\n  \"a\": 1,\n  \"statusLine\": 2\n  // one\n  // two\n\n}\n",
			want: "{\n  \"a\": 1\n  // one\n  // two\n\n}\n",
		},
		{
			name: "the removed member's end-of-line comment goes with it",
			in:   "{\n  \"a\": 1,\n  \"statusLine\": 2 // mine\n}\n",
			want: "{\n  \"a\": 1\n}\n",
		},
		{
			// The same rule for an inline block comment: it is written on the removed member's line,
			// behind its value, and describes that member. Left behind (which is what hujson does
			// with it) it sat behind the member in front and labeled that setting instead.
			name: "an inline block comment on the removed member's line goes with it too",
			in:   "{\n  \"a\": 1,\n  \"statusLine\": 2 /* mine */\n}\n",
			want: "{\n  \"a\": 1\n}\n",
		},
		{
			// Two block comments, still the removed member's line.
			name: "and when there are two behind the value",
			in:   "{\n  \"a\": 1,\n  \"statusLine\": 2 /* a */ /* b */\n}\n",
			want: "{\n  \"a\": 1\n}\n",
		},
		{
			// A block comment that spans lines opens on the removed member's line and goes whole.
			name: "a block comment that spans lines, opened on the removed member's line",
			in:   "{\n  \"a\": 1,\n  \"statusLine\": 2 /* multi\nline */\n}\n",
			want: "{\n  \"a\": 1\n}\n",
		},
		{
			// The comment after the line break is the object's footer and stays.
			name: "a footer on the lines behind the removed member's own comment stays",
			in:   "{\n  \"a\": 1,\n  \"statusLine\": 2 /* mine */\n  // footer\n}\n",
			want: "{\n  \"a\": 1\n  // footer\n}\n",
		},
		{
			// The removed member is the only one: nothing is left for its comment to describe.
			name: "the only member's inline block comment goes with it",
			in:   "{\n  \"statusLine\": 2 /* mine */\n}\n",
			want: "{\n}\n",
		},
		{
			// Both comments are written on the removed member's line: they describe it. The comma
			// behind the block comment is the document's trailing comma and stays.
			name: "the comments on the removed member's line go with it, comma in front or not",
			in:   "{\n  \"a\": 1,\n  \"statusLine\": 2 /* c */, // mine\n}\n",
			want: "{\n  \"a\": 1,\n}\n",
		},
		{
			// The comment sits on the previous member's line, behind its comma: it is written back
			// there, with the comma in front, instead of in front of the closing brace with the
			// indentation of the removed line.
			name: "a comment behind the previous member's comma goes back behind that comma",
			in:   "{\n  \"a\": 1, // keep\n  \"statusLine\": 2\n}\n",
			want: "{\n  \"a\": 1, // keep\n}\n",
		},
		{
			name: "and in front of the next member",
			in:   "{\n  \"a\": 1, // keep\n  \"statusLine\": 2,\n  \"b\": 2\n}\n",
			want: "{\n  \"a\": 1, // keep\n  \"b\": 2\n}\n",
		},
		{
			// The next member has no indentation of its own: the removed line's is what keeps it
			// off the comment's line.
			name: "in front of a next member written straight behind the comma",
			in:   "{\n  \"a\": 1, // keep\n  \"statusLine\": 2,\"b\": 2\n}\n",
			want: "{\n  \"a\": 1, // keep\n  \"b\": 2\n}\n",
		},
		{
			name: "in front of a next member with only spaces behind the comma",
			in:   "{\n  \"a\": 1, // keep\n  \"statusLine\": 2,  \"b\": 2\n}\n",
			want: "{\n  \"a\": 1, // keep\n  \"b\": 2\n}\n",
		},
		{
			// The blank line in front of the next member stays; no line of whitespace is left.
			name: "and in front of a next member behind a blank line",
			in:   "{\n  \"a\": 1, // keep\n  \"statusLine\": 2,\n\n  \"b\": 2\n}\n",
			want: "{\n  \"a\": 1, // keep\n\n  \"b\": 2\n}\n",
		},
		{
			name: "a trailing comma stays with the document",
			in:   "{\n  \"a\": 1,\n  \"statusLine\": 2,\n}\n",
			want: "{\n  \"a\": 1,\n}\n",
		},
		{
			// The removed member's own last line ends with an end-of-line comment, which hujson
			// takes along with the member; the forwarded comment keeps the brace line's indentation.
			name: "a comment behind the previous comma in front of an indented brace",
			in:   "{\n  \"a\": 1, // keep\n  \"statusLine\": 2 // mine\n  }\n",
			want: "{\n  \"a\": 1, // keep\n  }\n",
		},
		{
			// "// one" is written on the first statusLine's line, behind its comma, so it goes
			// with that member; the line break that ended the line stays in front of "a".
			name: "every duplicate goes, with the comments on their lines",
			in:   "{\"statusLine\": 1, // one\n \"a\": 1, \"statusLine\": 2 // two\n}",
			want: "{\n \"a\": 1\n}\n",
		},
		{
			name: "a document without members is left alone",
			in:   "{\n  // nothing to remove from\n}\n",
			want: "{\n  // nothing to remove from\n}\n",
		},
	}
	for _, tc := range cases {
		out := mustDelete(t, tc.in, "statusLine")
		assertEq(t, tc.name, out, tc.want)
		assertParses(t, out)
		// The same document written with "\r\n": every line break stays a "\r\n".
		out = mustDelete(t, withCRLF(tc.in), "statusLine")
		assertEq(t, tc.name+" (CRLF)", out, withCRLF(tc.want))
		assertParses(t, out)
	}
	// The removal of a last member that keeps an end-of-line comment in front of the brace used to
	// cut the '\r' off the "\r\n" in front of the brace.
	assertEq(t, "end-of-line comment before the brace (CRLF)", mustDelete(t, "{\r\n  \"a\": 1,\r\n  \"statusLine\": 1 // mine\r\n}", "statusLine"), "{\r\n  \"a\": 1\r\n}\r\n")
}

// TestUnwireKeepsEndOfLineCommentWithFollowingBlankLine (regression): the line break that ends a
// commented line doubles as the line break in front of the closing brace when nothing else
// follows. `{"a": 1 // keep\n\n}` came back without its blank line.
func TestUnwireKeepsEndOfLineCommentWithFollowingBlankLine(t *testing.T) {
	for _, in := range []string{
		"{\n  \"a\": 1 // keep\n\n}\n",
		"{\n  \"a\": 1 /* keep */\n\n}\n",
		"{\n  \"a\": 1 // keep\n\n  // footer\n}\n",
		"{\n  \"a\": 1 // keep\n\n\n}\n",
		"{\r\n  \"a\": 1 // keep\r\n\r\n}\r\n",
	} {
		wired, err := SetTopLevelObject([]byte(in), "statusLine", copilotStatusLineValue)
		if err != nil {
			t.Fatalf("SetTopLevelObject(%q): %v", in, err)
		}
		assertParses(t, wired)
		if !strings.Contains(string(wired), "// keep") && !strings.Contains(string(wired), "/* keep */") {
			t.Errorf("comment lost on wire:\n%q", wired)
		}
		back := mustDelete(t, string(wired), "statusLine")
		assertEq(t, "wire -> unwire", back, in)
	}
}
