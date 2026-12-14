package jsonc

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/FlameMida/agent-hud/internal/domain/config"
)

// Below: what `config unset` and a Config Studio save leave behind, for the documents whose
// layout a removal used to change. The rules are the wire's (document_removal_test.go); these run
// them through the config Store, which reads and writes config.jsonc.

func TestStoreUnsetHandsTheBraceLineToTheNextSetting(t *testing.T) {
	for _, eol := range []string{"\n", "\r\n"} {
		for _, tc := range []struct {
			name, in, want string
			keys           []string
		}{
			// The first setting goes, the next one continues on its line: it starts where the
			// removed one did, behind the comment on the opening brace, which used to swallow it.
			{"line comment on the opening brace",
				"{ // agent-hud configuration\n  \"locale\": \"en\", \"preset\": \"minimal\"\n}\n",
				"{ // agent-hud configuration\n  \"preset\": \"minimal\"\n}\n",
				[]string{"locale"}},
			{"the same inside a nested object",
				"{\n  \"layout\": { // grid\n    \"horizontalPadding\": 2, \"rows\": [[\"status\", \"model\"]]\n  }\n}\n",
				"{\n  \"layout\": { // grid\n    \"rows\": [[\"status\", \"model\"]]\n  }\n}\n",
				[]string{"layout.horizontalPadding"}},
			// A block comment written behind the previous setting's comma stays; a line comment
			// there always did.
			{"block comment behind the previous setting's comma",
				"{\n  \"locale\": \"en\", /* keep */\n  \"preset\": \"full\",\n  \"hudLocale\": \"inherit\"\n}\n",
				"{\n  \"locale\": \"en\", /* keep */\n  \"hudLocale\": \"inherit\"\n}\n",
				[]string{"preset"}},
			// The blank line in front of the trailing comma and the spaces in front of the closing
			// brace are the document's. The comma keeps its line: it moves behind the blank line,
			// to the member that is last now.
			{"blank line in front of the trailing comma",
				"{\n  \"locale\": \"en\",\n  \"preset\": \"full\" // c\n\n,\n}\n",
				"{\n  \"locale\": \"en\"\n\n,\n}\n",
				[]string{"preset"}},
			// A comment on the comma's line stays on it.
			{"comment behind the trailing comma",
				"{\n  \"locale\": \"en\",\n  \"preset\": \"full\"\n\n, // the comma\n}\n",
				"{\n  \"locale\": \"en\"\n\n, // the comma\n}\n",
				[]string{"preset"}},
			{"spaces in front of the closing brace",
				"{\n  \"locale\": \"en\",\n  \"preset\": \"full\" \n}\n",
				"{\n  \"locale\": \"en\" \n}\n",
				[]string{"preset"}},
			// The next setting's comment line keeps its indentation: the removed setting's own
			// indentation, which the removal forwards behind the previous member's end-of-line
			// comment, used to be added in front of it.
			{"a comment line of the next setting behind an end-of-line comment",
				"{\n  \"preset\": \"full\", // keep\n  \"locale\": \"en\",\n  // next\n  \"theme\": {}\n}\n",
				"{\n  \"preset\": \"full\", // keep\n  // next\n  \"theme\": {}\n}\n",
				[]string{"locale"}},
			// A note on the opening brace made of a block comment and then a line comment: the line
			// comment must be ended by a line break before the next setting, which the scan for it
			// has to find behind the block comment.
			{"a block comment and a line comment on the opening brace",
				"{ /* a */ // b\n  \"locale\": \"en\", \"preset\": \"minimal\"\n}\n",
				"{ /* a */ // b\n  \"preset\": \"minimal\"\n}\n",
				[]string{"locale"}},
			// The removed setting keeps an end-of-line comment of its own and the next one starts
			// on the line behind it: the comment describes the removed setting and goes with it.
			{"an end-of-line comment of the removed setting, the next one on a new line",
				"{\n  \"preset\": \"full\", \"locale\": \"en\", // mine\n  \"theme\": {}\n}\n",
				"{\n  \"preset\": \"full\",\n  \"theme\": {}\n}\n",
				[]string{"locale"}},
		} {
			store, cfgPath := newCommentStore(t, withEOL(tc.in, eol))
			if err := store.Unset(false, "", tc.keys); err != nil {
				t.Fatalf("%s (%q): Unset: %v", tc.name, eol, err)
			}
			assertConfigEq(t, tc.name+" ("+eol+")", cfgPath, withEOL(tc.want, eol))
		}
	}
}

// TestConfigStoreAcceptsFileEndingInsideLineComment: a config.jsonc whose last line is a comment
// with no line break behind it is valid JSONC. Reading it, setting and unsetting a setting and
// saving a draft all work, keep every comment, and give the document the line break it lacked.
func TestConfigStoreAcceptsFileEndingInsideLineComment(t *testing.T) {
	for _, eol := range []string{"\n", "\r\n"} {
		const in = "{ // file note\n  \"locale\": \"en\" // the locale\n} // end of file"
		store, cfgPath := newCommentStore(t, withEOL(in, eol))

		editable, err := store.LoadEditable(false, "")
		if err != nil || editable.Profile.Locale != "en" {
			t.Fatalf("LoadEditable (%q): locale %q err=%v", eol, editable.Profile.Locale, err)
		}
		profile, _, err := store.LoadEffective("", "")
		if err != nil || profile.Locale != "en" {
			t.Fatalf("LoadEffective (%q): locale %q err=%v", eol, profile.Locale, err)
		}

		if err := store.Set(false, "", map[string]string{"hudLocale": "inherit"}); err != nil {
			t.Fatalf("Set (%q): %v", eol, err)
		}
		// The line comment ends its line, so the comma that belongs behind it gets a line of its
		// own, and the new setting starts on the next line.
		assertConfigEq(t, "set ("+eol+")", cfgPath, withEOL("{ // file note\n  \"locale\": \"en\" // the locale\n,\n  \"hudLocale\": \"inherit\"\n} // end of file\n", eol))

		if err := store.Unset(false, "", []string{"hudLocale"}); err != nil {
			t.Fatalf("Unset (%q): %v", eol, err)
		}
		assertConfigEq(t, "set -> unset ("+eol+")", cfgPath, withEOL("{ // file note\n  \"locale\": \"en\" // the locale\n} // end of file\n", eol))

		// A draft from the Config Studio that removes a setting goes through the same editor.
		editable, err = store.LoadEditable(false, "")
		if err != nil {
			t.Fatalf("LoadEditable (%q): %v", eol, err)
		}
		draft := editable.Profile
		draft.Locale = ""
		if _, err := store.SaveDraft(false, "", editable.Profile, draft, editable.RawSHA256, false); err != nil {
			t.Fatalf("SaveDraft (%q): %v", eol, err)
		}
		// The object keeps the note on the line of its opening brace, and the file its own.
		assertConfigEq(t, "draft that removes the setting ("+eol+")", cfgPath, withEOL("{ // file note\n} // end of file\n", eol))
	}

	// What is not JSONC stays an error, and nothing is written.
	for _, in := range []string{
		"{\n  \"locale\": \"en\"\n} /* never closed",
		"{\n  \"locale\": \"en\"\n} garbage // and a comment",
	} {
		store, cfgPath := newCommentStore(t, in)
		if _, err := store.LoadEditable(false, ""); err == nil {
			t.Errorf("LoadEditable(%q) must fail", in)
		}
		if err := store.Set(false, "", map[string]string{"hudLocale": "inherit"}); err == nil {
			t.Errorf("Set on %q must fail", in)
		}
		if err := store.Unset(false, "", []string{"locale"}); err == nil {
			t.Errorf("Unset on %q must fail", in)
		}
		// The document does not parse, so it is compared byte for byte.
		if got := readConfig(t, cfgPath); got != in {
			t.Errorf("untouched %q:\n got: %q", in, got)
		}
	}
}

// TestStoreSetCreatesNestedObjectWithTheDocumentsLineEnding: a setting two levels deep that does
// not exist yet creates its parent objects. In a CRLF file every line it adds ends with CRLF.
// Unsetting the setting takes the objects it created with it again: they are left without a
// member and without a comment. What was in the file before is untouched, comment included, and
// the comma line that was needed behind the comment goes with the objects.
func TestStoreSetCreatesNestedObjectWithTheDocumentsLineEnding(t *testing.T) {
	const in = "{\r\n  \"locale\": \"en\" // keep\r\n}\r\n"
	store, cfgPath := newCommentStore(t, in)
	if err := store.Set(false, "", map[string]string{"layout.narrow.breakpoint": "80"}); err != nil {
		t.Fatalf("Set: %v", err)
	}
	got := readConfig(t, cfgPath)
	if n, cr := strings.Count(got, "\n"), strings.Count(got, "\r\n"); n != cr || n < 5 {
		t.Errorf("the object was not written with the document's line endings:\n%q", got)
	}
	if !strings.Contains(got, "\"locale\": \"en\" // keep\r\n") {
		t.Errorf("set lost the comment:\n%q", got)
	}
	// A line comment runs to the end of its line: the comma goes behind it, on a line of its own.
	assertConfigEq(t, "set", cfgPath, "{\r\n  \"locale\": \"en\" // keep\r\n,\r\n  \"layout\": {\r\n    \"narrow\": {\r\n      \"breakpoint\": 80\r\n    }\r\n  }\r\n}\r\n")
	if err := store.Unset(false, "", []string{"layout.narrow.breakpoint"}); err != nil {
		t.Fatalf("Unset: %v", err)
	}
	assertConfigEq(t, "set -> unset", cfgPath, in)
	got = readConfig(t, cfgPath)
	if n, cr := strings.Count(got, "\n"), strings.Count(got, "\r\n"); n != cr {
		t.Errorf("unset left a line ending that is not the document's:\n%q", got)
	}
}

// TestStoreRemovalKeepsHorizontalWhitespace: `config set` and `config unset` leave the spaces and
// tabs the user ended their lines with where they were. An unset of a setting that is the last
// member used to drop them, and so did one that emptied a nested object.
func TestStoreRemovalKeepsHorizontalWhitespace(t *testing.T) {
	for _, eol := range []struct{ name, crlf string }{{"LF", ""}, {"CRLF", "\r"}} {
		for _, tc := range []struct{ name, in string }{
			{"a space behind the last member", "{\n  \"hudLocale\": \"ja\" \n}\n"},
			{"a tab behind the brace", "{\t\n}\n"},
			{"a space behind each of two members", "{\n  \"hudLocale\": \"ja\",\n  \"preset\": \"full\" \n}\n"},
			{"a line comment on the brace line", "{ // note \n}\n"},
			{"a footer behind the setting", "{\n  \"hudLocale\": \"ja\" \n  /* footer */\n}\n"},
		} {
			in := tc.in
			if eol.crlf != "" {
				in = withCRLF(in)
			}
			label := tc.name + " (" + eol.name + ")"
			store, cfgPath := newCommentStore(t, in)
			if err := store.Set(false, "", map[string]string{"layout.horizontalPadding": "2"}); err != nil {
				t.Fatalf("%s: Set: %v", label, err)
			}
			added := readConfig(t, cfgPath)
			if added == in {
				t.Fatalf("%s: the setting was not added", label)
			}
			assertConfigEq(t, label+" (set)", cfgPath, added)
			if err := store.Unset(false, "", []string{"layout.horizontalPadding"}); err != nil {
				t.Fatalf("%s: Unset: %v", label, err)
			}
			assertConfigEq(t, label+" (unset)", cfgPath, in)
		}
	}
}

// TestStoreUnsetTakesAnEmptiedObjectWithTheSetting: an object that a removal leaves without a
// member goes with the setting when it keeps no comment, and stays when it does. `config unset` of
// the last setting in an object used to leave `"layout": {}` behind.
func TestStoreUnsetTakesAnEmptiedObjectWithTheSetting(t *testing.T) {
	for _, eol := range []struct{ name, crlf string }{{"LF", ""}, {"CRLF", "\r"}} {
		for _, tc := range []struct {
			name, in, want string
			keys           []string
		}{
			// Goes: the object held the setting and nothing else.
			{"an object for the setting alone",
				"{\n  \"locale\": \"en\",\n  \"layout\": {\n    \"horizontalPadding\": 2\n  }\n}\n",
				"{\n  \"locale\": \"en\"\n}\n",
				[]string{"layout.horizontalPadding"}},
			// Goes; the trailing comma in front of it stays, as in any other removal.
			{"behind a trailing comma",
				"{\n  \"locale\": \"en\", // keep\n  \"layout\": {\n    \"horizontalPadding\": 2\n  }\n}\n",
				"{\n  \"locale\": \"en\", // keep\n}\n",
				[]string{"layout.horizontalPadding"}},
			// Goes, all three of them.
			{"three levels, each for the setting inside it",
				"{\n  \"locale\": \"en\",\n  \"layout\": {\n    \"narrow\": {\n      \"hideSegments\": [\n        \"git\"\n      ]\n    }\n  }\n}\n",
				"{\n  \"locale\": \"en\"\n}\n",
				[]string{"layout.narrow.hideSegments"}},
			// Goes: the comments in front of the setting and behind it describe the setting.
			{"comments around the setting",
				"{\n  \"locale\": \"en\",\n  \"layout\": {\n\n    /* mine */\n    \"horizontalPadding\": 2 // mine too\n  }\n}\n",
				"{\n  \"locale\": \"en\"\n}\n",
				[]string{"layout.horizontalPadding"}},
			// Goes: a comment inside the removed value.
			{"a comment inside the value",
				"{\n  \"layout\": {\n    \"rows\": [\n      // one row\n      [\"git\"]\n    ]\n  }\n}\n",
				"{\n}\n",
				[]string{"layout.rows"}},
			// Goes; the blank line in front of the setting behind it is that setting's lead and stays.
			{"the first of two settings",
				"{\n  \"layout\": {\n    \"horizontalPadding\": 2\n  },\n\n  \"locale\": \"en\" // keep\n}\n",
				"{\n\n  \"locale\": \"en\" // keep\n}\n",
				[]string{"layout.horizontalPadding"}},
			// Stays: a comment in front of the object, on a line of its own.
			{"a comment in front of the object",
				"{\n  // my layout\n  \"layout\": {\n    \"horizontalPadding\": 2\n  },\n  \"locale\": \"en\"\n}\n",
				"{\n  // my layout\n  \"layout\": {\n  },\n  \"locale\": \"en\"\n}\n",
				[]string{"layout.horizontalPadding"}},
			// Stays: a comment behind its opening brace. The indented closing brace keeps its line.
			{"a line comment on the opening brace",
				"{\n  \"locale\": \"en\",\n  \"layout\": { // grid\n    \"horizontalPadding\": 2\n  }\n}\n",
				"{\n  \"locale\": \"en\",\n  \"layout\": { // grid\n  }\n}\n",
				[]string{"layout.horizontalPadding"}},
			{"a block comment on the opening brace",
				"{\n  \"locale\": \"en\",\n  \"layout\": { /* grid */\n    \"horizontalPadding\": 2\n  }\n}\n",
				"{\n  \"locale\": \"en\",\n  \"layout\": { /* grid */\n  }\n}\n",
				[]string{"layout.horizontalPadding"}},
			// Stays: a comment behind its closing brace.
			{"a comment behind the closing brace",
				"{\n  \"layout\": {\n    \"horizontalPadding\": 2\n  } /* the grid */,\n  \"locale\": \"en\"\n}\n",
				"{\n  \"layout\": {\n  } /* the grid */,\n  \"locale\": \"en\"\n}\n",
				[]string{"layout.horizontalPadding"}},
			// Stays: a comment between the value and the trailing comma belongs to the object, and
			// the blank line in front of it stays, as it does when the closing brace follows.
			{"a footer comment inside the object",
				"{\n  \"layout\": {\n    \"horizontalPadding\": 2,\n\n    // the end\n  }\n}\n",
				"{\n  \"layout\": {\n\n    // the end\n  }\n}\n",
				[]string{"layout.horizontalPadding"}},
			// Stays: another setting is in it.
			{"a setting beside it",
				"{\n  \"layout\": {\n    \"horizontalPadding\": 2,\n    \"narrow\": {\n      \"breakpoint\": 80\n    }\n  }\n}\n",
				"{\n  \"layout\": {\n    \"narrow\": {\n      \"breakpoint\": 80\n    }\n  }\n}\n",
				[]string{"layout.horizontalPadding"}},
			// Stays: a setting that is not agent-hud's is in it.
			{"a setting that is not agent-hud's",
				"{\n  \"layout\": {\n    \"horizontalPadding\": 2,\n    \"spacing\": \"wide\"\n  }\n}\n",
				"{\n  \"layout\": {\n    \"spacing\": \"wide\"\n  }\n}\n",
				[]string{"layout.horizontalPadding"}},
			// Stays: the object is written twice. Taking the last copy out would bring the copy in
			// front of it into effect.
			{"a duplicated object",
				"{\n  \"layout\": {\n    \"preset\": \"full\"\n  },\n  \"layout\": {\n    \"horizontalPadding\": 2\n  }\n}\n",
				"{\n  \"layout\": {\n    \"preset\": \"full\"\n  },\n  \"layout\": {\n  }\n}\n",
				[]string{"layout.horizontalPadding"}},
			// Stays: an object above it is written twice.
			{"a duplicated object above it",
				"{\n  \"layout\": {\n    \"rows\": []\n  },\n  \"layout\": {\n    \"narrow\": {\n      \"breakpoint\": 80\n    }\n  }\n}\n",
				"{\n  \"layout\": {\n    \"rows\": []\n  },\n  \"layout\": {\n    \"narrow\": {\n    }\n  }\n}\n",
				[]string{"layout.narrow.breakpoint"}},
		} {
			in, want := tc.in, tc.want
			if eol.crlf != "" {
				in, want = withCRLF(in), withCRLF(want)
			}
			label := tc.name + " (" + eol.name + ")"
			store, cfgPath := newCommentStore(t, in)
			if err := store.Unset(false, "", tc.keys); err != nil {
				t.Fatalf("%s: Unset: %v", label, err)
			}
			assertConfigEq(t, label, cfgPath, want)
			if _, _, err := store.LoadEffective(t.TempDir(), ""); err != nil {
				t.Errorf("%s: the document left behind does not load: %v", label, err)
			}
		}
	}
}

// TestStoreUnsetOfSeveralSettingsPrunesWhatTheyEmptiedTogether: settings removed in one command
// are taken out before their objects are judged: an object that held the two of them goes, and so
// does the object that held that one.
func TestStoreUnsetOfSeveralSettingsPrunesWhatTheyEmptiedTogether(t *testing.T) {
	const in = "{\n  \"locale\": \"en\", // keep\n  \"thresholds\": {\n    \"context\": {\n      \"warn\": 70,\n      \"critical\": 90\n    }\n  }\n}\n"
	store, cfgPath := newCommentStore(t, in)
	if err := store.Unset(false, "", []string{"thresholds.context.warn", "thresholds.context.critical"}); err != nil {
		t.Fatalf("Unset: %v", err)
	}
	assertConfigEq(t, "two settings, two objects", cfgPath, "{\n  \"locale\": \"en\", // keep\n}\n")

	// Removing them one after the other ends the same way.
	store, cfgPath = newCommentStore(t, in)
	if err := store.Unset(false, "", []string{"thresholds.context.warn"}); err != nil {
		t.Fatalf("Unset(first): %v", err)
	}
	assertConfigEq(t, "one setting gone, one stays", cfgPath,
		"{\n  \"locale\": \"en\", // keep\n  \"thresholds\": {\n    \"context\": {\n      \"critical\": 90\n    }\n  }\n}\n")
	if err := store.Unset(false, "", []string{"thresholds.context.critical"}); err != nil {
		t.Fatalf("Unset(second): %v", err)
	}
	assertConfigEq(t, "both settings gone", cfgPath, "{\n  \"locale\": \"en\", // keep\n}\n")

	// The upper object stays when it holds another pair.
	store, cfgPath = newCommentStore(t, "{\n  \"thresholds\": {\n    \"context\": {\n      \"warn\": 70\n    },\n    \"quota\": {\n      \"warn\": 60\n    }\n  }\n}\n")
	if err := store.Unset(false, "", []string{"thresholds.context.warn"}); err != nil {
		t.Fatalf("Unset(context): %v", err)
	}
	assertConfigEq(t, "the pair beside it keeps the object", cfgPath,
		"{\n  \"thresholds\": {\n    \"quota\": {\n      \"warn\": 60\n    }\n  }\n}\n")
	profile, _, err := store.LoadEffective(t.TempDir(), "")
	// An unset setting falls back to the preset's default; the pair beside it is the file's.
	if err != nil || profile.Thresholds.Context.Warn == 70 || profile.Thresholds.Quota.Warn != 60 {
		t.Fatalf("LoadEffective: %+v err=%v", profile.Thresholds, err)
	}
}

// TestStoreSaveDraftTakesAnEmptiedObjectWithTheSetting: a Config Studio save that clears the last
// setting of a group takes the group's object with it, as `config unset` does, and a save that
// puts another setting somewhere else keeps the file readable and the check of what the document
// means content.
func TestStoreSaveDraftTakesAnEmptiedObjectWithTheSetting(t *testing.T) {
	const in = "{\n  \"locale\": \"en\", // keep\n  \"thresholds\": {\n    \"context\": {\n      \"warn\": 70,\n      \"critical\": 90\n    }\n  }\n}\n"
	store, cfgPath := newCommentStore(t, in)
	editable, err := store.LoadEditable(false, "")
	if err != nil || editable.Profile.Thresholds.Context.Warn != 70 {
		t.Fatalf("LoadEditable: %v (warn %v)", err, editable.Profile.Thresholds.Context.Warn)
	}
	draft := config.CloneProfile(editable.Profile)
	draft.Thresholds.Context.Warn = 0
	sha, err := store.SaveDraft(false, "", editable.Profile, draft, editable.RawSHA256, false)
	if err != nil {
		t.Fatalf("SaveDraft(one): %v", err)
	}
	const one = "{\n  \"locale\": \"en\", // keep\n  \"thresholds\": {\n    \"context\": {\n      \"critical\": 90\n    }\n  }\n}\n"
	assertConfigEq(t, "one setting cleared", cfgPath, one)
	if sha != sha256Hex([]byte(readConfig(t, cfgPath))) {
		t.Errorf("SaveDraft returned the digest of some other document")
	}
	draft.Thresholds.Context.Critical = 0
	if _, err := store.SaveDraft(false, "", editable.Profile, draft, sha, true); err != nil {
		t.Fatalf("SaveDraft(both): %v", err)
	}
	assertConfigEq(t, "the last setting cleared", cfgPath, "{\n  \"locale\": \"en\", // keep\n}\n")
	// Undo puts the document of the save before back.
	if err := store.Undo(false, ""); err != nil {
		t.Fatalf("Undo: %v", err)
	}
	assertConfigEq(t, "undo", cfgPath, one)

	// A save that clears both settings of an object and adds another setting elsewhere: the check
	// of what the document means accounts for the objects that went with the settings.
	store, cfgPath = newCommentStore(t, in)
	editable, err = store.LoadEditable(false, "")
	if err != nil {
		t.Fatalf("LoadEditable(again): %v", err)
	}
	draft = config.CloneProfile(editable.Profile)
	draft.Thresholds.Context.Warn = 0
	draft.Thresholds.Context.Critical = 0
	draft.Layout.Rows = []config.RowSpec{{Left: []string{"git", "quota"}}}
	if _, err := store.SaveDraft(false, "", editable.Profile, draft, editable.RawSHA256, false); err != nil {
		t.Fatalf("SaveDraft(swap): %v", err)
	}
	got := readConfig(t, cfgPath)
	if strings.Contains(got, "thresholds") || strings.Contains(got, "warn") || !strings.Contains(got, "\"rows\"") || !strings.Contains(got, "// keep") {
		t.Errorf("save that swaps the settings:\n got: %q", got)
	}
	profile, _, err := store.LoadEffective(t.TempDir(), "")
	if err != nil || len(profile.Layout.Rows) != 1 {
		t.Fatalf("LoadEffective after the swap: %+v err=%v", profile.Layout, err)
	}
}

// TestStoreSaveDraftEditsAndRemovesInOneSave: a Config Studio save often changes one setting and
// clears the last one of a group at the same time. The save must write the file, and the check of
// what the document means must stay with the removals. It used to be decided by comparing a count
// of pointers (the removed settings plus the objects that went with them) with a count of
// operations, which are the same number exactly when the draft changes as many settings as the
// removals empty objects: the check then ran on a document that holds the edit and refused the save
// with "removing ... would change what the document means". One change plus one emptied object is
// the common shape in the Studio (change any field, then take the padding down to 0). The other
// rows are the shapes in which the two counts collide as well, and the rows at the end are pure
// removals that prune nothing; their count never collided, so the check was skipped for them.
func TestStoreSaveDraftEditsAndRemovesInOneSave(t *testing.T) {
	for _, eol := range []struct{ name, crlf string }{{"LF", ""}, {"CRLF", "\r"}} {
		for _, tc := range []struct {
			name string
			in   string
			mut  func(p *config.Profile)
			want string
		}{
			// One change, one removal, one object gone: the finding.
			{"one change and one emptied object",
				"{\n  \"locale\": \"en\", // lang\n  \"layout\": {\n    \"horizontalPadding\": 2\n  }\n}\n",
				func(p *config.Profile) { p.Locale = "ja"; p.Layout.HorizontalPadding = 0 },
				"{\n  \"locale\": \"ja\", // lang\n}\n"},
			// One change, two removals, one object gone: 3 pointers against 3 operations.
			{"one change, two removals and one emptied object",
				"{\n  \"locale\": \"en\",\n  \"hudLocale\": \"ja\",\n  \"layout\": {\n    \"horizontalPadding\": 2\n  }\n}\n",
				func(p *config.Profile) { p.Locale = "ja"; p.HUDLocale = ""; p.Layout.HorizontalPadding = 0 },
				"{\n  \"locale\": \"ja\"\n}\n"},
			// Two changes, one removal, two objects gone: 3 pointers against 3 operations.
			{"two changes, one removal and two emptied objects",
				"{\n  \"locale\": \"en\",\n  \"hudLocale\": \"ja\",\n  \"thresholds\": {\n    \"context\": {\n      \"warn\": 70\n    }\n  }\n}\n",
				func(p *config.Profile) { p.Locale = "ja"; p.HUDLocale = "en"; p.Thresholds.Context.Warn = 0 },
				"{\n  \"locale\": \"ja\",\n  \"hudLocale\": \"en\"\n}\n"},
			// The same inside a host override, where the pointers are one level deeper.
			{"one change and one emptied object in a host override",
				"{\n  \"locale\": \"en\",\n  \"hostOverrides\": {\n    \"kimi\": {\n      \"preset\": \"full\",\n      \"layout\": {\n        \"horizontalPadding\": 2\n      }\n    }\n  }\n}\n",
				func(p *config.Profile) {
					override := config.CloneProfile(*p.HostOverrides["kimi"])
					override.Preset = "minimal"
					override.Layout.HorizontalPadding = 0
					p.HostOverrides["kimi"] = &override
				},
				"{\n  \"locale\": \"en\",\n  \"hostOverrides\": {\n    \"kimi\": {\n      \"preset\": \"minimal\"\n    }\n  }\n}\n"},
			// A removal of a setting whose object keeps a comment prunes nothing: the check runs,
			// and the document means what it meant minus the setting.
			{"a pure removal whose object keeps a comment",
				"{\n  \"locale\": \"en\",\n  \"layout\": { // keep\n    \"horizontalPadding\": 2\n  }\n}\n",
				func(p *config.Profile) { p.Layout.HorizontalPadding = 0 },
				"{\n  \"locale\": \"en\",\n  \"layout\": { // keep\n  }\n}\n"},
			// A top-level setting has no object to prune. The comma behind the comment on locale's
			// line stays where it was, behind the removed setting, as in every other removal.
			{"a pure removal of a top-level setting",
				"{\n  \"locale\": \"en\", // lang\n  \"hudLocale\": \"ja\"\n}\n",
				func(p *config.Profile) { p.HUDLocale = "" },
				"{\n  \"locale\": \"en\", // lang\n}\n"},
		} {
			in, want := tc.in, tc.want
			if eol.crlf != "" {
				in, want = withCRLF(in), withCRLF(want)
			}
			label := tc.name + " (" + eol.name + ")"
			store, cfgPath := newCommentStore(t, in)
			editable, err := store.LoadEditable(false, "")
			if err != nil {
				t.Fatalf("%s: LoadEditable: %v", label, err)
			}
			draft := config.CloneProfile(editable.Profile)
			tc.mut(&draft)
			sha, err := store.SaveDraft(false, "", editable.Profile, draft, editable.RawSHA256, false)
			if err != nil {
				t.Fatalf("%s: SaveDraft: %v", label, err)
			}
			assertConfigEq(t, label, cfgPath, want)
			if sha != sha256Hex([]byte(readConfig(t, cfgPath))) {
				t.Errorf("%s: SaveDraft returned the digest of some other document", label)
			}
			// The undo backup holds the previous file, byte for byte.
			assertConfigEq(t, label+": the undo backup", filepath.Join(filepath.Dir(cfgPath), "config.undo.jsonc"), in)
			// What the file says now is what the draft asked for. An unset setting falls back to the
			// preset's default, so only the changed settings are read back; the host override is
			// taken as it is on disk, through the override path.
			if _, _, err := store.LoadEffective(t.TempDir(), ""); err != nil {
				t.Errorf("%s: the document left behind does not load: %v", label, err)
			}
		}
	}
}

// TestStoreSaveDraftMixedSaveReadsBackTheChangedSettings: the values of the saves above, read
// back through the store: the edited setting is the draft's, the cleared one is the preset's
// default again, and a host override keeps the values the draft left in it.
func TestStoreSaveDraftMixedSaveReadsBackTheChangedSettings(t *testing.T) {
	store, cfgPath := newCommentStore(t, "{\n  \"locale\": \"en\", // lang\n  \"layout\": {\n    \"horizontalPadding\": 2\n  }\n}\n")
	editable, err := store.LoadEditable(false, "")
	if err != nil {
		t.Fatalf("LoadEditable: %v", err)
	}
	draft := config.CloneProfile(editable.Profile)
	draft.Locale = "ja"
	draft.Layout.HorizontalPadding = 0
	if _, err := store.SaveDraft(false, "", editable.Profile, draft, editable.RawSHA256, false); err != nil {
		t.Fatalf("SaveDraft: %v", err)
	}
	assertConfigEq(t, "the saved file", cfgPath, "{\n  \"locale\": \"ja\", // lang\n}\n")
	profile, _, err := store.LoadEffective(t.TempDir(), "")
	if err != nil || profile.Locale != "ja" || profile.Layout.HorizontalPadding != 0 {
		t.Fatalf("LoadEffective after the save: locale=%q padding=%d err=%v, want ja and 0", profile.Locale, profile.Layout.HorizontalPadding, err)
	}

	store, cfgPath = newCommentStore(t, "{\n  \"locale\": \"en\",\n  \"hostOverrides\": {\n    \"kimi\": {\n      \"preset\": \"full\",\n      \"layout\": {\n        \"horizontalPadding\": 2\n      }\n    }\n  }\n}\n")
	editable, err = store.LoadEditable(false, "")
	if err != nil {
		t.Fatalf("LoadEditable (host override): %v", err)
	}
	draft = config.CloneProfile(editable.Profile)
	override := config.CloneProfile(*draft.HostOverrides["kimi"])
	override.Preset = "minimal"
	override.Layout.HorizontalPadding = 0
	draft.HostOverrides["kimi"] = &override
	if _, err := store.SaveDraft(false, "", editable.Profile, draft, editable.RawSHA256, false); err != nil {
		t.Fatalf("SaveDraft (host override): %v", err)
	}
	assertConfigEq(t, "the saved file (host override)", cfgPath,
		"{\n  \"locale\": \"en\",\n  \"hostOverrides\": {\n    \"kimi\": {\n      \"preset\": \"minimal\"\n    }\n  }\n}\n")
	profile, _, err = store.LoadEffective(t.TempDir(), "")
	if err != nil || profile.HostOverrides["kimi"] == nil || profile.HostOverrides["kimi"].Preset != "minimal" || profile.HostOverrides["kimi"].Layout.HorizontalPadding != 0 {
		t.Fatalf("LoadEffective after the save (host override): %+v err=%v, want kimi preset minimal and padding 0", profile.HostOverrides, err)
	}
}
