package jsonc

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/tailscale/hujson"

	"github.com/FlameMida/agent-hud/internal/domain/config"
)

// Below: the comment rules of the config Store, the other user of the JSONC editors. `config set`,
// `config unset` and a Config Studio save all go through setPointerLossless and removePointer, so
// they share the rules of wire, restore and unwire (see document_rules_test.go):
//
//   - A setting that is added and removed again leaves the document as it was, byte for byte.
//   - An object that a removal leaves without a member goes with the setting when it keeps no
//     comment and neither it nor an object above it is written twice (store_removal_test.go).
//     One that keeps a comment stays, comment and all.
//   - A setting set to the value it already has is left as it is written, and a command that
//     changes nothing writes nothing.
//   - A removed setting takes along the comments that introduce it and what is written on its own
//     line, exactly as if the user had written the document with that setting in it and deleted
//     the line. Every other comment stays: a note on the opening brace, footers in front of the
//     closing brace, the end-of-line comment of another setting.
//   - Duplicate names resolve to the last one, the setting a reader honors.

// newCommentStore writes config.jsonc into a fresh config directory.
func newCommentStore(t *testing.T, initial string) (*Store, string) {
	t.Helper()
	cfgDir := t.TempDir()
	cfgPath := filepath.Join(cfgDir, "config.jsonc")
	if err := os.WriteFile(cfgPath, []byte(initial), 0o600); err != nil {
		t.Fatalf("write config.jsonc: %v", err)
	}
	return NewStore(cfgDir), cfgPath
}

func readConfig(t *testing.T, cfgPath string) string {
	t.Helper()
	b, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatalf("read %s: %v", cfgPath, err)
	}
	return string(b)
}

// assertConfigEq compares the config file on disk with want and checks that it still parses.
func assertConfigEq(t *testing.T, label, cfgPath, want string) {
	t.Helper()
	got := readConfig(t, cfgPath)
	if got != want {
		t.Errorf("%s:\n got: %q\nwant: %q", label, got, want)
	}
	if _, err := StandardizeToJSON([]byte(got)); err != nil {
		t.Errorf("%s: config.jsonc no longer parses: %v\n%s", label, err, got)
	}
}

// commentsIn lists the comments of a JSONC document, in order.
func commentsIn(doc string) []string {
	var out []string
	start := 0
	inLine, inBlock := false, false
	for i := 0; i < len(doc); i++ {
		switch {
		case inLine:
			if doc[i] == '\n' {
				inLine = false
				out = append(out, doc[start:i])
			}
		case inBlock:
			if strings.HasPrefix(doc[i:], "*/") {
				inBlock = false
				out = append(out, doc[start:i+2])
			}
		case strings.HasPrefix(doc[i:], "//"):
			start, inLine = i, true
		case strings.HasPrefix(doc[i:], "/*"):
			start, inBlock = i, true
		}
	}
	return out
}

// TestStoreSetThenUnsetReturnsTheDocument (regression): `config set` moves an end-of-line comment
// of the last setting onto that setting, and a comment-only document's note onto the first
// setting added. `config unset` used to remove a setting with hujson's bare "remove", which takes
// whatever comments it finds behind it, so the note of `{ /* file note: see docs */ }` was
// destroyed by a set followed by an unset.
func TestStoreSetThenUnsetReturnsTheDocument(t *testing.T) {
	for _, tc := range []struct{ name, in string }{
		{"note on the opening brace", "{ /* file note: see docs */ }\n"},
		{"note on the opening brace, CRLF", "{ /* file note: see docs */ }\r\n"},
		{"end-of-line comment on the last setting", "// h\n{\n  \"preset\": \"full\" // eol\n}\n"},
		{"end-of-line comment on the last setting, CRLF", "// h\r\n{\r\n  \"preset\": \"full\" // eol\r\n}\r\n"},
		{"footer in front of the closing brace", "{\n  \"preset\": \"full\",\n  // footer\n}\n"},
		{"footer comment lines in front of a blank line", "{\n  \"preset\": \"full\",\n  // one\n  // two\n\n}\n"},
		{"end-of-line comment followed by a blank line", "{\n  \"preset\": \"full\" // eol\n\n}\n"},
		{"header and footer comments", "// header\n{\n  // lead\n  \"preset\": \"full\" /* inline */\n  // footer\n\n}\n"},
		{"line comment on the opening brace", "{ // file note\n  \"preset\": \"full\"\n}\n"},
		{"a blank line in front of the last setting", "{\n  \"$schema\": \"https://example.com/a.schema.json\",\n\n  \"preset\": \"full\"\n}\n"},
		{"trailing comma", "{\n  \"preset\": \"full\",\n}\n"},
		{"trailing comma behind an end-of-line comment", "{\n  \"preset\": \"full\", // eol\n}\n"},
		{"trailing comma behind an end-of-line comment, CRLF", "{\r\n  \"preset\": \"full\", // eol\r\n}\r\n"},
		{"trailing comma behind a tab-separated comment", "{\n  \"preset\": \"full\",\t// tab comment\n}\n"},
		{"end-of-line comment that itself contains a comma", "{\n  \"preset\": \"full\" // eol,\n}\n"},
		{"a setting that is not last carries the comment", "{\n  \"preset\": \"full\", // keep\n  \"theme\": {\n    \"icons\": \"emoji\"\n  }\n}\n"},
		{"a setting with its own lead comment", "{\n  // the theme\n  \"theme\": {\n    \"icons\": \"emoji\"\n  }\n}\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store, cfgPath := newCommentStore(t, tc.in)
			if err := store.Set(false, "", map[string]string{"locale": "ja", "hudLocale": "inherit"}); err != nil {
				t.Fatalf("Set: %v", err)
			}
			wired := readConfig(t, cfgPath)
			// Wire keeps every comment the user wrote.
			for _, comment := range commentsIn(tc.in) {
				if strings.Count(wired, comment) < strings.Count(tc.in, comment) {
					t.Errorf("comment %q lost on set:\n%s", comment, wired)
				}
			}
			if eolOf(tc.in) == "\r\n" && strings.Count(wired, "\n") != strings.Count(wired, "\r\n") {
				t.Errorf("config.jsonc mixes line endings after set:\n%q", wired)
			}
			// The settings are in effect.
			profile, _, err := store.LoadEffective(t.TempDir(), "")
			if err != nil || profile.Locale != "ja" || profile.HUDLocale != "inherit" {
				t.Fatalf("LoadEffective after set: locale=%q hudLocale=%q err=%v", profile.Locale, profile.HUDLocale, err)
			}

			// Unwire, in both orders, gives the user's document back.
			for _, keys := range [][]string{{"hudLocale", "locale"}, {"locale", "hudLocale"}} {
				if err := os.WriteFile(cfgPath, []byte(wired), 0o600); err != nil {
					t.Fatalf("restore wired config: %v", err)
				}
				if err := store.Unset(false, "", keys); err != nil {
					t.Fatalf("Unset(%v): %v", keys, err)
				}
				assertConfigEq(t, "after unset "+strings.Join(keys, " "), cfgPath, tc.in)
			}
		})
	}

	// The wired documents themselves, for the layouts the regression is about.
	for _, tc := range []struct {
		name, in, want string
		kvs            map[string]string
	}{
		{
			name: "set into a comment-only document",
			in:   "{ /* file note: see docs */ }\n",
			kvs:  map[string]string{"locale": "en", "hudLocale": "inherit"},
			want: "{ /* file note: see docs */\n  \"hudLocale\": \"inherit\",\n  \"locale\": \"en\"\n}\n",
		},
		{
			name: "set after an end-of-line comment",
			in:   "// h\n{\n  \"preset\": \"full\" // eol\n}\n",
			kvs:  map[string]string{"locale": "en"},
			// The comment stays on the line of the setting it annotates; the comma follows.
			want: "// h\n{\n  \"preset\": \"full\" // eol\n,\n  \"locale\": \"en\"\n}\n",
		},
		{
			name: "set in front of a footer comment",
			in:   "{\n  \"preset\": \"full\",\n  // footer\n}\n",
			kvs:  map[string]string{"locale": "en"},
			// A footer is written on its own line: the new setting goes in above it, and the
			// trailing comma moves behind it.
			want: "{\n  \"preset\": \"full\",\n  \"locale\": \"en\",\n  // footer\n}\n",
		},
		{
			name: "set into a document with a trailing comma",
			in:   "{\n  \"preset\": \"full\",\n}\n",
			kvs:  map[string]string{"locale": "en"},
			// The trailing comma moves behind the new last setting.
			want: "{\n  \"preset\": \"full\",\n  \"locale\": \"en\",\n}\n",
		},
		{
			name: "set after a trailing comma behind an end-of-line comment",
			in:   "{\n  \"preset\": \"full\", // eol\n}\n",
			kvs:  map[string]string{"locale": "en"},
			// The comma moves to the line below the comment and on to the new last setting.
			want: "{\n  \"preset\": \"full\" // eol\n,\n  \"locale\": \"en\",\n}\n",
		},
		{
			name: "set after a comma on a line of its own",
			in:   "{\n  \"preset\": \"full\"\n,\n}\n",
			kvs:  map[string]string{"locale": "en"},
			// The comma keeps its line; the new setting starts on the next one, as in any other
			// document, and no empty line appears between the two.
			want: "{\n  \"preset\": \"full\"\n,\n  \"locale\": \"en\",\n}\n",
		},
		{
			name: "set after a comment behind a comma on a line of its own",
			in:   "{\n  \"preset\": \"full\"\n, // note\n}\n",
			kvs:  map[string]string{"locale": "en"},
			// The comment describes the setting in front of it, so it moves onto that setting's
			// line, in front of the comma, the way any other end-of-line comment does. Unset puts
			// it back behind the comma.
			want: "{\n  \"preset\": \"full\"\n // note\n,\n  \"locale\": \"en\",\n}\n",
		},
	} {
		store, cfgPath := newCommentStore(t, tc.in)
		if err := store.Set(false, "", tc.kvs); err != nil {
			t.Fatalf("%s: Set: %v", tc.name, err)
		}
		assertConfigEq(t, tc.name, cfgPath, tc.want)
	}
}

// TestStoreTrailingCommaBehindAComment: the one layout a round trip does not return byte for byte.
// A comment written between a value and its trailing comma cannot be told apart from a comment
// behind the comma once both sit behind the value, so the comma comes to stand in front of the
// first. Nothing is lost, and from then on the document is a fixed point.
func TestStoreTrailingCommaBehindAComment(t *testing.T) {
	const in = "{\n  \"preset\": \"full\" /* c */, // keep\n}\n"
	const settled = "{\n  \"preset\": \"full\", /* c */ // keep\n}\n"
	const wired = "{\n  \"preset\": \"full\" /* c */ // keep\n,\n  \"locale\": \"en\",\n}\n"
	for round, start := range []string{in, settled} {
		store, cfgPath := newCommentStore(t, start)
		if err := store.Set(false, "", map[string]string{"locale": "en"}); err != nil {
			t.Fatalf("round %d: Set: %v", round+1, err)
		}
		assertConfigEq(t, "round "+string(rune('0'+round+1))+": set", cfgPath, wired)
		if err := store.Unset(false, "", []string{"locale"}); err != nil {
			t.Fatalf("round %d: Unset: %v", round+1, err)
		}
		assertConfigEq(t, "round "+string(rune('0'+round+1))+": unset", cfgPath, settled)
	}
}

// TestStoreUnsetTakesTheCommentOfTheRemovedSetting: a comment written on a setting's line goes
// with that setting, also when `config set` was what put it there. Before the fix the comment
// floated onto whichever setting was appended last and labeled that one instead.
func TestStoreUnsetTakesTheCommentOfTheRemovedSetting(t *testing.T) {
	const in = "{\n  \"preset\": \"full\",\n  \"hudLocale\": \"inherit\" // keep\n}\n"
	store, cfgPath := newCommentStore(t, in)
	if err := store.Set(false, "", map[string]string{"locale": "en"}); err != nil {
		t.Fatalf("Set: %v", err)
	}
	assertConfigEq(t, "set", cfgPath, "{\n  \"preset\": \"full\",\n  \"hudLocale\": \"inherit\" // keep\n,\n  \"locale\": \"en\"\n}\n")

	// The comment sits where a handwritten document with the same settings would have it, and
	// unset treats it the same way: it describes hudLocale and leaves with hudLocale.
	if err := store.Unset(false, "", []string{"hudLocale"}); err != nil {
		t.Fatalf("Unset: %v", err)
	}
	assertConfigEq(t, "unset the commented setting", cfgPath, "{\n  \"preset\": \"full\",\n  \"locale\": \"en\"\n}\n")

	// Unsetting only the setting that was added returns the document as it was.
	store, cfgPath = newCommentStore(t, in)
	if err := store.Set(false, "", map[string]string{"locale": "en"}); err != nil {
		t.Fatalf("Set: %v", err)
	}
	if err := store.Unset(false, "", []string{"locale"}); err != nil {
		t.Fatalf("Unset: %v", err)
	}
	assertConfigEq(t, "unset the appended setting", cfgPath, in)
}

func TestStoreUnsetKeepsTheCommentsOfTheDocument(t *testing.T) {
	for _, tc := range []struct {
		name, in, want string
	}{
		{
			name: "footer in front of the closing brace",
			in:   "{\n  \"locale\": \"en\",\n  // footer\n}\n",
			want: "{\n  // footer\n}\n",
		},
		{
			// hujson's bare "remove" handed the removed setting every comment up to the
			// first blank line behind it, which took these two footer lines along.
			name: "footer comment lines in front of a blank line",
			in:   "{\n  \"locale\": \"en\",\n  // one\n  // two\n\n}\n",
			want: "{\n  // one\n  // two\n\n}\n",
		},
		{
			name: "block comment on the opening brace",
			in:   "{ /* file note */ \"locale\": \"en\" }\n",
			want: "{ /* file note */ }\n",
		},
		{
			name: "line comment on the opening brace",
			in:   "{ // file note\n  \"locale\": \"en\"\n}\n",
			want: "{ // file note\n}\n",
		},
		{
			// The comment sat on the previous setting's line, behind its comma. hujson moves it
			// in front of the closing brace, with the indentation of the removed line; it is
			// written back behind the comma it was written behind.
			name: "a comment behind the previous setting's comma goes back behind that comma",
			in:   "{\n  \"preset\": \"full\", // keep\n  \"locale\": \"en\"\n}\n",
			want: "{\n  \"preset\": \"full\", // keep\n}\n",
		},
		{
			name: "the indentation in front of an indented closing brace stays",
			in:   "{\n  \"preset\": \"full\", // keep\n  \"locale\": \"en\"\n  }\n",
			want: "{\n  \"preset\": \"full\", // keep\n  }\n",
		},
		{
			name: "in front of the next setting",
			in:   "{\n  \"preset\": \"full\", // keep\n  \"locale\": \"en\",\n  \"theme\": {}\n}\n",
			want: "{\n  \"preset\": \"full\", // keep\n  \"theme\": {}\n}\n",
		},
		{
			// No line of leftover whitespace between the comment and the blank line.
			name: "in front of a next setting behind a blank line",
			in:   "{\n  \"preset\": \"full\", // keep\n  \"locale\": \"en\",\n\n  \"theme\": {}\n}\n",
			want: "{\n  \"preset\": \"full\", // keep\n\n  \"theme\": {}\n}\n",
		},
		{
			name: "the removed setting's own end-of-line comment goes with it",
			in:   "{\n  \"preset\": \"full\", // keep\n  \"locale\": \"en\" // mine\n}\n",
			want: "{\n  \"preset\": \"full\", // keep\n}\n",
		},
		{
			// Written behind the removed setting on its own line, a block comment describes it as
			// much as a line comment does, and goes with it. It used to be left in front of the
			// closing brace, which put it on the line of the setting in front, as its label.
			name: "the removed setting's own inline block comment goes with it",
			in:   "{\n  \"preset\": \"full\",\n  \"locale\": \"en\" /* d */\n}\n",
			want: "{\n  \"preset\": \"full\"\n}\n",
		},
		{
			// A block comment on the lines after the removed setting's own is a footer and stays.
			name: "a block comment on a line of its own behind the removed setting stays",
			in:   "{\n  \"preset\": \"full\",\n  \"locale\": \"en\"\n  /* d */\n}\n",
			want: "{\n  \"preset\": \"full\"\n  /* d */\n}\n",
		},
		{
			name: "a trailing comma stays with the document",
			in:   "{\n  \"preset\": \"full\",\n  \"locale\": \"en\",\n}\n",
			want: "{\n  \"preset\": \"full\",\n}\n",
		},
		{
			name: "the lead of the removed setting goes with it",
			in:   "{\n  // the locale\n  \"locale\": \"en\",\n  \"preset\": \"full\" // keep\n}\n",
			want: "{\n  \"preset\": \"full\" // keep\n}\n",
		},
		{
			name: "a setting that is not there changes nothing",
			in:   "{\n  \"preset\": \"full\"\n}\n",
			want: "{\n  \"preset\": \"full\"\n}\n",
		},
		{
			name: "nothing left but a comment",
			in:   "// header\n{ // brace\n  // lead\n  \"locale\": \"en\" // eol\n  // footer\n}\n",
			want: "// header\n{ // brace\n  // footer\n}\n",
		},
	} {
		for _, eol := range []struct{ name, crlf string }{{"LF", ""}, {"CRLF", "\r"}} {
			in, want := tc.in, tc.want
			if eol.crlf != "" {
				in, want = withCRLF(in), withCRLF(want)
			}
			store, cfgPath := newCommentStore(t, in)
			if err := store.Unset(false, "", []string{"locale"}); err != nil {
				t.Fatalf("%s (%s): Unset: %v", tc.name, eol.name, err)
			}
			assertConfigEq(t, tc.name+" ("+eol.name+")", cfgPath, want)
		}
	}
}

// TestStoreDuplicateNamesFollowTheReader: a JSON reader honors the LAST of duplicate names. An
// edit to the first one changed nothing a reader would see, and an unset that removed only the
// first one left the setting in effect behind.
func TestStoreDuplicateNamesFollowTheReader(t *testing.T) {
	const in = "{\n  \"locale\": \"zh\",\n  \"preset\": \"full\",\n  \"locale\": \"fr\" // in effect\n}\n"
	store, cfgPath := newCommentStore(t, in)
	if err := store.Set(false, "", map[string]string{"locale": "ja"}); err != nil {
		t.Fatalf("Set: %v", err)
	}
	assertConfigEq(t, "set edits the setting in effect", cfgPath, "{\n  \"locale\": \"zh\",\n  \"preset\": \"full\",\n  \"locale\": \"ja\" // in effect\n}\n")
	profile, _, err := store.LoadEffective(t.TempDir(), "")
	if err != nil || profile.Locale != "ja" {
		t.Fatalf("LoadEffective: locale=%q err=%v, want the edited value", profile.Locale, err)
	}

	if err := store.Unset(false, "", []string{"locale"}); err != nil {
		t.Fatalf("Unset: %v", err)
	}
	// Every member named locale goes; the other setting keeps its comment.
	assertConfigEq(t, "unset removes every duplicate", cfgPath, "{\n  \"preset\": \"full\"\n}\n")

	// A parent object that is written twice. Readers either merge the two objects or take the last
	// one whole; under either rule a copy of the setting left in any of them is read (and a copy
	// in the shadowed object is what remains once the last one loses its own). So the setting is
	// edited in the last copy, where a later value wins, and removed from every copy. It used to
	// be removed from the last copy alone, and the shadowed value came back into effect.
	const nested = "{\n  \"layout\": {\n    \"horizontalPadding\": 1 // shadowed\n  },\n  \"layout\": {\n    \"horizontalPadding\": 2 // in effect\n  }\n}\n"
	store, cfgPath = newCommentStore(t, nested)
	if err := store.Set(false, "", map[string]string{"layout.horizontalPadding": "9"}); err != nil {
		t.Fatalf("Set(nested): %v", err)
	}
	assertConfigEq(t, "set inside the object in effect", cfgPath,
		"{\n  \"layout\": {\n    \"horizontalPadding\": 1 // shadowed\n  },\n  \"layout\": {\n    \"horizontalPadding\": 9 // in effect\n  }\n}\n")
	if err := store.Unset(false, "", []string{"layout.horizontalPadding"}); err != nil {
		t.Fatalf("Unset(nested): %v", err)
	}
	assertConfigEq(t, "unset removes the setting from every copy", cfgPath,
		"{\n  \"layout\": {\n  },\n  \"layout\": {\n  }\n}\n")
	profile, _, err = store.LoadEffective(t.TempDir(), "")
	if err != nil || profile.Layout.HorizontalPadding != 0 {
		t.Fatalf("LoadEffective after the unset: horizontalPadding=%d err=%v, want the setting gone", profile.Layout.HorizontalPadding, err)
	}

	// The setting only the shadowed copy holds is read as well, so it is removed as well.
	store, cfgPath = newCommentStore(t, "{\n  \"layout\": {\n    \"horizontalPadding\": 1 // shadowed\n  },\n  \"layout\": {\n    \"narrow\": {\n      \"breakpoint\": 80\n    }\n  }\n}\n")
	if err := store.Unset(false, "", []string{"layout.horizontalPadding"}); err != nil {
		t.Fatalf("Unset(shadowed copy only): %v", err)
	}
	assertConfigEq(t, "unset reaches a shadowed copy", cfgPath, "{\n  \"layout\": {\n  },\n  \"layout\": {\n    \"narrow\": {\n      \"breakpoint\": 80\n    }\n  }\n}\n")

	// Two levels down, and a copy of the parent that is not an object at all.
	store, cfgPath = newCommentStore(t, "{\n  \"layout\": {\n    \"narrow\": {\n      \"breakpoint\": 60 // shadowed\n    }\n  },\n  \"layout\": \"not an object\",\n  \"layout\": {\n    \"narrow\": {\n      \"breakpoint\": 120 // in effect\n    },\n    \"narrow\": {\n    }\n  }\n}\n")
	if err := store.Unset(false, "", []string{"layout.narrow.breakpoint"}); err != nil {
		t.Fatalf("Unset(two levels, duplicated again): %v", err)
	}
	assertConfigEq(t, "unset descends into every copy at every level", cfgPath,
		"{\n  \"layout\": {\n    \"narrow\": {\n    }\n  },\n  \"layout\": \"not an object\",\n  \"layout\": {\n    \"narrow\": {\n    },\n    \"narrow\": {\n    }\n  }\n}\n")

	// Nothing to remove in any copy: the file is left byte for byte, with its time stamp, and no
	// undo backup is written.
	const untouched = "{\n  \"layout\": {\n    \"rows\": []\n  },\n  \"layout\": 5,\n  \"layout\": {\n  }\n}\n"
	store, cfgPath = newCommentStore(t, untouched)
	before, statErr := os.Stat(cfgPath)
	if statErr != nil {
		t.Fatalf("stat: %v", statErr)
	}
	if err := store.Unset(false, "", []string{"layout.horizontalPadding"}); err != nil {
		t.Fatalf("Unset(absent under duplicates): %v", err)
	}
	after, statErr := os.Stat(cfgPath)
	if statErr != nil || !after.ModTime().Equal(before.ModTime()) {
		t.Errorf("an unset that reached no copy rewrote the file (stat err: %v)", statErr)
	}
	if _, statErr := os.Stat(filepath.Join(store.configDir, "config.undo.jsonc")); !os.IsNotExist(statErr) {
		t.Errorf("an unset that removed nothing wrote an undo backup (stat err: %v)", statErr)
	}
	assertConfigEq(t, "an absent setting under duplicated parents changes nothing", cfgPath, untouched)
}

// TestStoreNestedSettingRoundTrip: the rules hold inside nested objects too.
func TestStoreNestedSettingRoundTrip(t *testing.T) {
	const in = "{\r\n  \"layout\": {\r\n    \"narrow\": {\r\n      \"breakpoint\": 80 // keep nested\r\n    }\r\n  },\r\n  \"locale\": \"en\" // keep\r\n}\r\n"
	store, cfgPath := newCommentStore(t, in)
	// Existing settings are edited in place; only the value changes.
	if err := store.Set(false, "", map[string]string{"layout.narrow.breakpoint": "100", "locale": "ja"}); err != nil {
		t.Fatalf("Set: %v", err)
	}
	const edited = "{\r\n  \"layout\": {\r\n    \"narrow\": {\r\n      \"breakpoint\": 100 // keep nested\r\n    }\r\n  },\r\n  \"locale\": \"ja\" // keep\r\n}\r\n"
	assertConfigEq(t, "set in place", cfgPath, edited)

	// A setting added behind one that carries an end-of-line comment, and removed again.
	if err := store.Set(false, "", map[string]string{"hudLocale": "inherit"}); err != nil {
		t.Fatalf("Set(append): %v", err)
	}
	assertConfigEq(t, "set after an end-of-line comment", cfgPath,
		"{\r\n  \"layout\": {\r\n    \"narrow\": {\r\n      \"breakpoint\": 100 // keep nested\r\n    }\r\n  },\r\n  \"locale\": \"ja\" // keep\r\n,\r\n  \"hudLocale\": \"inherit\"\r\n}\r\n")
	if err := store.Unset(false, "", []string{"hudLocale"}); err != nil {
		t.Fatalf("Unset(append): %v", err)
	}
	assertConfigEq(t, "unset the appended setting", cfgPath, edited)

	// A setting added inside a nested object that ends with a comment, and removed again.
	if err := store.Set(false, "", map[string]string{"layout.narrow.hideSegments": "git,quota"}); err != nil {
		t.Fatalf("Set(nested append): %v", err)
	}
	assertConfigEq(t, "set inside a nested object", cfgPath,
		"{\r\n  \"layout\": {\r\n    \"narrow\": {\r\n      \"breakpoint\": 100 // keep nested\r\n,\r\n      \"hideSegments\": [\r\n        \"git\",\r\n        \"quota\"\r\n      ]\r\n    }\r\n  },\r\n  \"locale\": \"ja\" // keep\r\n}\r\n")
	if err := store.Unset(false, "", []string{"layout.narrow.hideSegments"}); err != nil {
		t.Fatalf("Unset(nested append): %v", err)
	}
	assertConfigEq(t, "unset inside a nested object", cfgPath, edited)

	// Removing the last nested setting takes the objects that held it with it, as they keep neither
	// a member nor a comment (the comment on the setting's own line goes with the setting); the
	// settings beside them stay, comment included.
	if err := store.Unset(false, "", []string{"layout.narrow.breakpoint"}); err != nil {
		t.Fatalf("Unset(nested): %v", err)
	}
	assertConfigEq(t, "unset a nested setting", cfgPath, "{\r\n  \"locale\": \"ja\" // keep\r\n}\r\n")
	// The same file again, with one more setting in the object: that one stays, and so does the
	// object.
	store, cfgPath = newCommentStore(t, in)
	if err := store.Set(false, "", map[string]string{"layout.narrow.hideSegments": "git,quota"}); err != nil {
		t.Fatalf("Set(sibling): %v", err)
	}
	if err := store.Unset(false, "", []string{"layout.narrow.breakpoint"}); err != nil {
		t.Fatalf("Unset(nested, sibling): %v", err)
	}
	assertConfigEq(t, "unset a nested setting beside another", cfgPath,
		"{\r\n  \"layout\": {\r\n    \"narrow\": {\r\n      \"hideSegments\": [\r\n        \"git\",\r\n        \"quota\"\r\n      ]\r\n    }\r\n  },\r\n  \"locale\": \"en\" // keep\r\n}\r\n")
}

// TestStoreSetInPlaceKeepsTheLineEnding: a setting that exists is edited in place, and only its
// value changes. A value with line breaks of its own (an array) is written with the document's
// line ending, not with the "\n" encoding/json emits, and the comment behind it stays.
func TestStoreSetInPlaceKeepsTheLineEnding(t *testing.T) {
	for _, eol := range []struct{ name, crlf string }{{"LF", ""}, {"CRLF", "\r"}} {
		in := "{\n  \"layout\": {\n    \"narrow\": {\n      \"hideSegments\": [\n        \"git\"\n      ] // the hidden ones\n    }\n  }\n}\n"
		want := "{\n  \"layout\": {\n    \"narrow\": {\n      \"hideSegments\": [\n        \"git\",\n        \"quota\"\n      ] // the hidden ones\n    }\n  }\n}\n"
		if eol.crlf != "" {
			in, want = withCRLF(in), withCRLF(want)
		}
		store, cfgPath := newCommentStore(t, in)
		if err := store.Set(false, "", map[string]string{"layout.narrow.hideSegments": "git,quota"}); err != nil {
			t.Fatalf("Set (%s): %v", eol.name, err)
		}
		assertConfigEq(t, "set in place ("+eol.name+")", cfgPath, want)
	}
}

// TestStoreUnsetOfAnAbsentSettingWritesNothing: removing a setting the document does not have is a
// no-op. It must not rewrite the file, so no undo backup appears and `config undo` has nothing to
// restore that the user never changed.
func TestStoreUnsetOfAnAbsentSettingWritesNothing(t *testing.T) {
	const in = "{\n  \"preset\": \"full\" // keep\n}\n"
	for _, keys := range [][]string{{"locale"}, {"locale", "hudLocale"}, {"layout.horizontalPadding"}} {
		store, cfgPath := newCommentStore(t, in)
		before, err := os.Stat(cfgPath)
		if err != nil {
			t.Fatalf("stat: %v", err)
		}
		if err := store.Unset(false, "", keys); err != nil {
			t.Fatalf("Unset(%v): %v", keys, err)
		}
		if _, err := os.Stat(filepath.Join(store.configDir, "config.undo.jsonc")); !os.IsNotExist(err) {
			t.Errorf("Unset(%v) of settings the document does not have wrote an undo backup", keys)
		}
		after, err := os.Stat(cfgPath)
		if err != nil {
			t.Fatalf("stat: %v", err)
		}
		if !after.ModTime().Equal(before.ModTime()) {
			t.Errorf("Unset(%v) of settings the document does not have rewrote the file", keys)
		}
		assertConfigEq(t, "unset absent "+strings.Join(keys, " "), cfgPath, in)
	}
}

// TestStoreSetToTheSameValueChangesNothing: a setting that is set to the value it already has is left
// exactly as it is written — re-encoding it would drop the comments inside an array or an object
// and normalize its layout, to no effect — and a command that changes nothing writes nothing: no
// new undo backup, the same time stamp.
func TestStoreSetToTheSameValueChangesNothing(t *testing.T) {
	const in = "{\n  // narrow screens\n  \"layout\": {\n    \"narrow\": {\n      \"hideSegments\": [\n        \"git\", // the essentials\n        \"quota\"\n      ]\n    },\n    \"horizontalPadding\": 2\n  },\n  \"hudLocale\": \"\\u006aa\", // an escaped \"ja\"\n}\n"
	store, cfgPath := newCommentStore(t, in)
	before, err := os.Stat(cfgPath)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if err := store.Set(false, "", map[string]string{
		"layout.narrow.hideSegments": "git,quota",
		"layout.horizontalPadding":   "2",
		"hudLocale":                  "ja",
	}); err != nil {
		t.Fatalf("Set: %v", err)
	}
	assertConfigEq(t, "the same values", cfgPath, in)
	if _, err := os.Stat(filepath.Join(store.configDir, "config.undo.jsonc")); !os.IsNotExist(err) {
		t.Errorf("a set that changed nothing wrote an undo backup")
	}
	after, err := os.Stat(cfgPath)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if !after.ModTime().Equal(before.ModTime()) {
		t.Errorf("a set that changed nothing rewrote the file")
	}
	profile, _, err := store.LoadEffective(t.TempDir(), "")
	if err != nil || profile.HUDLocale != "ja" {
		t.Fatalf("LoadEffective: hudLocale=%q err=%v", profile.HUDLocale, err)
	}

	// A different value is written, as before. What was written inside the old value goes with it.
	if err := store.Set(false, "", map[string]string{"layout.narrow.hideSegments": "git"}); err != nil {
		t.Fatalf("Set(another value): %v", err)
	}
	assertConfigEq(t, "another value", cfgPath, "{\n  // narrow screens\n  \"layout\": {\n    \"narrow\": {\n      \"hideSegments\": [\n        \"git\"\n      ]\n    },\n    \"horizontalPadding\": 2\n  },\n  \"hudLocale\": \"\\u006aa\", // an escaped \"ja\"\n}\n")

	// A number is compared as it is written: 2.0 is not the 2 that was asked for.
	store, cfgPath = newCommentStore(t, "{\n  \"layout\": {\n    \"horizontalPadding\": 2.0 // keep\n  }\n}\n")
	if err := store.Set(false, "", map[string]string{"layout.horizontalPadding": "2"}); err != nil {
		t.Fatalf("Set(2.0 -> 2): %v", err)
	}
	assertConfigEq(t, "number as written", cfgPath, "{\n  \"layout\": {\n    \"horizontalPadding\": 2 // keep\n  }\n}\n")

	// An object given back with its keys in another order, the way a Config Studio save hands it
	// over, is the same value too.
	doc, err := hujson.Parse([]byte("{\n  \"hostOverrides\": {\n    \"kimi\": {\n      \"preset\": \"minimal\", // one row only\n      \"hudLocale\": \"ja\"\n    }\n  }\n}\n"))
	if err != nil {
		t.Fatal(err)
	}
	beforeDoc := string(doc.Pack())
	if err := setPointerLossless(&doc, "/hostOverrides/kimi", map[string]any{"hudLocale": "ja", "preset": "minimal"}); err != nil {
		t.Fatalf("setPointerLossless: %v", err)
	}
	if string(doc.Pack()) != beforeDoc {
		t.Errorf("an object set to the value it already has was re-encoded:\n got: %q\nwant: %q", doc.Pack(), beforeDoc)
	}
}

// TestStoreSaveDraftKeepsComments: a Config Studio save removes and adds settings through the same
// rules as the CLI.
func TestStoreSaveDraftKeepsComments(t *testing.T) {
	const in = "{ /* file note */\n  \"locale\": \"en\" // the locale\n}\n"
	store, cfgPath := newCommentStore(t, in)
	editable, err := store.LoadEditable(false, "")
	if err != nil {
		t.Fatalf("LoadEditable: %v", err)
	}

	// Remove locale, add hudLocale: the note on the brace line stays, the comment on locale's
	// line goes with it.
	draft := editable.Profile
	draft.Locale, draft.HUDLocale = "", "en"
	sha, err := store.SaveDraft(false, "", editable.Profile, draft, editable.RawSHA256, false)
	if err != nil {
		t.Fatalf("SaveDraft: %v", err)
	}
	assertConfigEq(t, "save a draft", cfgPath, "{ /* file note */\n  \"hudLocale\": \"en\"\n}\n")
	if sha != sha256Hex([]byte(readConfig(t, cfgPath))) {
		t.Errorf("SaveDraft returned the digest of some other document")
	}

	// Undo puts the previous document back, byte for byte.
	if err := store.Undo(false, ""); err != nil {
		t.Fatalf("Undo: %v", err)
	}
	assertConfigEq(t, "undo", cfgPath, in)

	// A draft that removes a setting and adds it back leaves the document as it was.
	draft = editable.Profile
	draft.Locale = ""
	if _, err := store.SaveDraft(false, "", editable.Profile, draft, editable.RawSHA256, true); err != nil {
		t.Fatalf("SaveDraft(remove): %v", err)
	}
	assertConfigEq(t, "save a draft that removes a setting", cfgPath, "{ /* file note */ }\n")
	if _, err := store.SaveDraft(false, "", draft, editable.Profile, sha256Hex([]byte(readConfig(t, cfgPath))), false); err != nil {
		t.Fatalf("SaveDraft(add back): %v", err)
	}
	assertConfigEq(t, "save a draft that adds it back", cfgPath, "{ /* file note */\n  \"locale\": \"en\"\n}\n")

	// Removing the last setting returns the note to the opening brace.
	editable, err = store.LoadEditable(false, "")
	if err != nil {
		t.Fatalf("LoadEditable: %v", err)
	}
	draft = editable.Profile
	draft.Locale = ""
	if _, err := store.SaveDraft(false, "", editable.Profile, draft, editable.RawSHA256, false); err != nil {
		t.Fatalf("SaveDraft(empty): %v", err)
	}
	assertConfigEq(t, "save a draft that empties the object", cfgPath, "{ /* file note */ }\n")
	profile, _, err := store.LoadEffective(t.TempDir(), "")
	// An unset setting falls back to the preset's default, "auto" for the locale.
	if err != nil || profile.Locale != "auto" {
		t.Fatalf("LoadEffective after emptying: locale=%q err=%v", profile.Locale, err)
	}
}

// TestStoreSaveDraftThatChangesNothingWritesNothing: a Config Studio save that changes nothing
// writes nothing. It used to write the file out again as it was and to replace the undo backup
// with the very document it was there to bring back, so that `config undo` after such a save put
// the file back on itself and the step before it was gone.
func TestStoreSaveDraftThatChangesNothingWritesNothing(t *testing.T) {
	undoPath := func(store *Store) string { return filepath.Join(store.configDir, "config.undo.jsonc") }
	const in = "{\n  \"locale\": \"en\", // the locale\n  \"layout\": {\n    \"rows\": [[\"git\", \"quota\"]] // the essentials\n  }\n}\n"
	store, cfgPath := newCommentStore(t, in)
	editable, err := store.LoadEditable(false, "")
	if err != nil {
		t.Fatalf("LoadEditable: %v", err)
	}
	draft := config.CloneProfile(editable.Profile)
	draft.Locale = "ja"
	sha, err := store.SaveDraft(false, "", editable.Profile, draft, editable.RawSHA256, false)
	if err != nil {
		t.Fatalf("SaveDraft(change): %v", err)
	}
	changed := readConfig(t, cfgPath)
	if changed == in {
		t.Fatalf("the first save did not change the file")
	}
	// The rows are typed in the shorthand in the file and held in the object form by the profile:
	// a draft that spells a value it already holds another way changes nothing either.
	for _, tc := range []struct {
		name, sha string
		force     bool
	}{
		{"with the digest of the file", sha, false},
		{"forced, with a stale digest", "stale", true},
	} {
		before, err := os.Stat(cfgPath)
		if err != nil {
			t.Fatalf("stat: %v", err)
		}
		got, err := store.SaveDraft(false, "", draft, draft, tc.sha, tc.force)
		if err != nil {
			t.Fatalf("SaveDraft(same draft, %s): %v", tc.name, err)
		}
		if want := sha256Hex([]byte(changed)); got != want {
			t.Errorf("SaveDraft(same draft, %s) returned the digest %s, want the digest of the file %s", tc.name, got, want)
		}
		assertConfigEq(t, "the same draft again, "+tc.name, cfgPath, changed)
		after, err := os.Stat(cfgPath)
		if err != nil {
			t.Fatalf("stat: %v", err)
		}
		if !after.ModTime().Equal(before.ModTime()) {
			t.Errorf("SaveDraft(same draft, %s) rewrote a file it did not change", tc.name)
		}
	}
	// The undo backup still holds the document the real change replaced, and undo brings it back.
	assertConfigEq(t, "the undo backup", undoPath(store), in)
	if err := store.Undo(false, ""); err != nil {
		t.Fatalf("Undo: %v", err)
	}
	assertConfigEq(t, "undo", cfgPath, in)
}

// TestStoreSetRowsAsTypedChangesNothing: the value a setting holds is compared with the value as
// typed as well as with the value the coercion hands on. Rows typed in the row shorthand
// [["git","quota"]] arrive at the document as [{"left":["git","quota"]}] and 85.0 as 85, so
// `config set layout.rows=...` with the very rows the file holds used to have the array re-encoded
// in the object form: the same setting, but the shorthand the user wrote and the comments inside
// it were gone, and a new undo backup appeared for a change that changed nothing. The setting the
// loader reads is checked too: what is left as written must be the value that was asked for.
func TestStoreSetRowsAsTypedChangesNothing(t *testing.T) {
	oneRow := []config.RowSpec{{Left: []string{"git"}}}
	twoRows := []config.RowSpec{{Left: []string{"git", "quota"}}}
	for _, tc := range []struct {
		name, key, typed, file string
		fine                   func(config.Profile) bool // the setting in effect is the one asked for
	}{
		{"rows in the shorthand, with comments inside", "layout.rows", `[["git","quota"]]`,
			"{\n  \"layout\": {\n    // one row\n    \"rows\": [\n      [\"git\", \"quota\"] // the essentials\n    ]\n  }\n}\n",
			func(p config.Profile) bool { return reflect.DeepEqual(p.Layout.Rows, twoRows) }},
		{"a row in the object form", "layout.rows", `[{"left":["git"],"right":[]}]`,
			"{\n  \"layout\": {\n    \"rows\": [\n      { \"left\": [\"git\"], \"right\": [] } // right is empty on purpose\n    ]\n  }\n}\n",
			func(p config.Profile) bool {
				// "right": [] reads back as no right side, as an absent right does.
				return len(p.Layout.Rows) == 1 && reflect.DeepEqual(p.Layout.Rows[0].Left, []string{"git"}) && len(p.Layout.Rows[0].Right) == 0
			}},
		{"narrow rows in the shorthand", "layout.narrow.rows", `[["git"]]`,
			"{\n  \"layout\": {\n    \"narrow\": {\n      // one row on narrow screens\n      \"rows\": [\n        [\"git\"]\n      ]\n    }\n  }\n}\n",
			func(p config.Profile) bool { return reflect.DeepEqual(p.Layout.Narrow.Rows, oneRow) }},
		{"rows of a host override in the shorthand", "hostOverrides.claude.layout.rows", `[["git"]]`,
			"{\n  \"hostOverrides\": {\n    \"claude\": {\n      \"layout\": {\n        \"rows\": [ [ \"git\" ] ] // spaces and all\n      }\n    }\n  }\n}\n",
			func(p config.Profile) bool {
				return p.HostOverrides["claude"] != nil && reflect.DeepEqual(p.HostOverrides["claude"].Layout.Rows, oneRow)
			}},
		{"narrow rows of a host override in the shorthand", "hostOverrides.claude.layout.narrow.rows", `[["git"],["quota"]]`,
			"{\n  \"hostOverrides\": {\n    \"claude\": {\n      \"layout\": {\n        \"narrow\": {\n          \"rows\": [\n            [\"git\"],\n            [\"quota\"] // the second one\n          ]\n        }\n      }\n    }\n  }\n}\n",
			func(p config.Profile) bool {
				c := p.HostOverrides["claude"]
				return c != nil && reflect.DeepEqual(c.Layout.Narrow.Rows, []config.RowSpec{{Left: []string{"git"}}, {Left: []string{"quota"}}})
			}},
		{"a number with a fraction", "thresholds.context.warn", "85.0",
			"{\n  \"thresholds\": {\n    \"context\": {\n      \"warn\": 85.0 // keep the fraction\n    }\n  }\n}\n",
			func(p config.Profile) bool { return p.Thresholds.Context.Warn == 85 }},
		{"a number with a trailing zero", "cost.fxRateCNY", "7.20",
			"{\n  \"cost\": {\n    \"fxRateCNY\": 7.20 // keep\n  }\n}\n",
			func(p config.Profile) bool { return p.Cost.FXRateCNY == 7.2 }},
	} {
		for _, eol := range []struct{ name, crlf string }{{"LF", ""}, {"CRLF", "\r"}} {
			label := tc.name + " (" + eol.name + ")"
			in := tc.file
			if eol.crlf != "" {
				in = withCRLF(in)
			}
			store, cfgPath := newCommentStore(t, in)
			before, err := os.Stat(cfgPath)
			if err != nil {
				t.Fatalf("stat: %v", err)
			}
			if err := store.Set(false, "", map[string]string{tc.key: tc.typed}); err != nil {
				t.Fatalf("%s: Set: %v", label, err)
			}
			assertConfigEq(t, "the value as typed", cfgPath, in)
			if _, err := os.Stat(filepath.Join(store.configDir, "config.undo.jsonc")); !os.IsNotExist(err) {
				t.Errorf("%s: a set that changed nothing wrote an undo backup", label)
			}
			after, err := os.Stat(cfgPath)
			if err != nil {
				t.Fatalf("stat: %v", err)
			}
			if !after.ModTime().Equal(before.ModTime()) {
				t.Errorf("%s: a set that changed nothing rewrote the file", label)
			}
			profile, _, err := store.LoadEffective(t.TempDir(), "")
			if err != nil {
				t.Fatalf("%s: LoadEffective: %v", label, err)
			}
			if !tc.fine(profile) {
				t.Errorf("%s: the setting left as written is not the value that was asked for: %#v", label, profile)
			}
		}
	}

	// What is written does not change: a value that differs from the typed one is written in the
	// form the coercion hands on, a missing setting is added in it, and the object form typed over
	// the shorthand still rewrites the array.
	const oneRowShorthand = "{\n  \"layout\": {\n    \"rows\": [ [ \"git\" ] ] // one row\n  }\n}\n"
	store, cfgPath := newCommentStore(t, oneRowShorthand)
	if err := store.Set(false, "", map[string]string{"layout.rows": `[["git"],["quota"]]`}); err != nil {
		t.Fatalf("Set(another value): %v", err)
	}
	assertConfigEq(t, "another value typed in the shorthand", cfgPath, "{\n  \"layout\": {\n    \"rows\": [\n      {\n        \"left\": [\n          \"git\"\n        ]\n      },\n      {\n        \"left\": [\n          \"quota\"\n        ]\n      }\n    ] // one row\n  }\n}\n")
	store, cfgPath = newCommentStore(t, "{\n}\n")
	if err := store.Set(false, "", map[string]string{"layout.rows": `[["git"]]`}); err != nil {
		t.Fatalf("Set(missing): %v", err)
	}
	assertConfigEq(t, "a missing setting", cfgPath, "{\n  \"layout\": {\n    \"rows\": [\n      {\n        \"left\": [\n          \"git\"\n        ]\n      }\n    ]\n  }\n}\n")
	store, cfgPath = newCommentStore(t, oneRowShorthand)
	if err := store.Set(false, "", map[string]string{"layout.rows": `[{"left":["git"]}]`}); err != nil {
		t.Fatalf("Set(object form over the shorthand): %v", err)
	}
	assertConfigEq(t, "the object form typed over the shorthand", cfgPath, "{\n  \"layout\": {\n    \"rows\": [\n      {\n        \"left\": [\n          \"git\"\n        ]\n      }\n    ] // one row\n  }\n}\n")

	// The text of a string setting is its value, quotes included: `locale="ja"` sets the string
	// "ja" with its quotes, also over a file that holds "ja" without them.
	store, cfgPath = newCommentStore(t, "{\n  \"locale\": \"ja\"\n}\n")
	if err := store.Set(false, "", map[string]string{"locale": `"ja"`}); err != nil {
		t.Fatalf("Set(locale with quotes): %v", err)
	}
	assertConfigEq(t, "a string setting holds its quotes", cfgPath, "{\n  \"locale\": \"\\\"ja\\\"\"\n}\n")

	// A number is still compared as it is written: 85.0 is not the 85 that was asked for.
	store, cfgPath = newCommentStore(t, "{\n  \"thresholds\": {\n    \"context\": {\n      \"warn\": 85.0 // keep\n    }\n  }\n}\n")
	if err := store.Set(false, "", map[string]string{"thresholds.context.warn": "85"}); err != nil {
		t.Fatalf("Set(85.0 -> 85): %v", err)
	}
	assertConfigEq(t, "number as written", cfgPath, "{\n  \"thresholds\": {\n    \"context\": {\n      \"warn\": 85 // keep\n    }\n  }\n}\n")

	// The undo history: a real change, then the same rows typed again leaves the file and the undo
	// backup as they are, and `config undo` still restores what the real change replaced.
	store, cfgPath = newCommentStore(t, oneRowShorthand)
	undoPath := filepath.Join(store.configDir, "config.undo.jsonc")
	if err := store.Set(false, "", map[string]string{"layout.rows": `[["git"],["quota"]]`}); err != nil {
		t.Fatalf("Set(real change): %v", err)
	}
	changed := readConfig(t, cfgPath)
	backup, err := os.ReadFile(undoPath)
	if err != nil {
		t.Fatalf("read undo backup: %v", err)
	}
	if string(backup) != oneRowShorthand {
		t.Fatalf("the undo backup does not hold the replaced document:\n%q", backup)
	}
	if err := store.Set(false, "", map[string]string{"layout.rows": `[{"left":["git"]},{"left":["quota"]}]`}); err != nil {
		t.Fatalf("Set(the same rows as written): %v", err)
	}
	assertConfigEq(t, "the same rows again", cfgPath, changed)
	if again, err := os.ReadFile(undoPath); err != nil || !bytes.Equal(again, backup) {
		t.Errorf("the same rows again replaced the undo backup (err=%v)\n got: %q\nwant: %q", err, again, backup)
	}
	if err := store.Undo(false, ""); err != nil {
		t.Fatalf("Undo: %v", err)
	}
	assertConfigEq(t, "undo", cfgPath, string(backup))

	// The workspace file follows the same rule.
	cwd := t.TempDir()
	wsPath := filepath.Join(cwd, ".agent-hud.jsonc")
	const ws = "{\n  \"layout\": {\n    \"rows\": [\n      [\"git\"] // the only one\n    ]\n  }\n}\n"
	if err := os.WriteFile(wsPath, []byte(ws), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := store.Set(true, cwd, map[string]string{"layout.rows": `[["git"]]`}); err != nil {
		t.Fatalf("Set(--project): %v", err)
	}
	assertConfigEq(t, "the workspace file", wsPath, ws)
	if _, err := os.Stat(filepath.Join(cwd, ".agent-hud.undo.jsonc")); !os.IsNotExist(err) {
		t.Errorf("Set(--project) that changed nothing wrote an undo backup")
	}
}

// TestTypedDocument: the value as typed is a document of its own for an array, an object, a number
// or a boolean, and never for a string setting, whose text is its value.
func TestTypedDocument(t *testing.T) {
	for _, tc := range []struct {
		raw   string
		typed any
		doc   bool
	}{
		{`[["git","quota"]]`, []config.RowSpec{{Left: []string{"git", "quota"}}}, true},
		{`{ "left": ["git"], "right": [] }`, []config.RowSpec{{Left: []string{"git"}, Right: []string{}}}, true},
		{`["git"]`, []string{"git"}, true},
		{`85.0`, float64(85), true},
		{`7.20`, float64(7.2), true},
		{`2`, 2, true},
		{`true`, true, true},
		{"  85.0\n", float64(85), true},
		{"git,quota", []string{"git", "quota"}, false},
		{"", []string{}, false},
		{"", "", false},
		{"+2", 2, false},
		{"TRUE", true, false},
		{"NaN", float64(0), false},
		{"85 85", 85, false},
		{`["git"] trailing`, []string{"git"}, false},
		{`["git"] ["quota"]`, []string{"git"}, false},
		{`85 }`, 85, false},
		{`["git",]`, []string{"git"}, false},
		{`"ja"`, "ja", false},
		{`"ja"`, `"ja"`, false},
		{`["git"]`, `["git"]`, false},
		{`{"left":["git"]}`, map[string]any{"left": []string{"git"}}, true},
	} {
		got := typedDocument(tc.raw, tc.typed)
		if tc.doc && string(got) != tc.raw {
			t.Errorf("typedDocument(%q, %#v) = %q, want the text", tc.raw, tc.typed, got)
		}
		if !tc.doc && got != nil {
			t.Errorf("typedDocument(%q, %#v) = %q, want nil", tc.raw, tc.typed, got)
		}
	}
}
