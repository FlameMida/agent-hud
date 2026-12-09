package jsonc

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/FlameMida/agent-hud/internal/domain/config"
)

// Below: what the undo backup holds, and what `config unset` answers where the pointer leads
// nowhere. The backup is the one thing `config undo` restores, so it must be the previous file byte
// for byte, whatever the edit that replaced it did to the bytes it parsed.

// undoBackup reads config.undo.jsonc next to cfgPath.
func undoBackup(t *testing.T, cfgPath string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(filepath.Dir(cfgPath), "config.undo.jsonc"))
	if err != nil {
		t.Fatalf("read the undo backup: %v", err)
	}
	return string(b)
}

// TestStoreUnsetBackupIsThePreviousFile: the document an edit parses aliases the bytes it was
// parsed from, and a removal rewrites parts of them in place (the comment the member in front keeps
// behind its comma, to begin with). The backup used to be written from those same bytes, and held
// a file that no longer parsed; `config undo` then restored it and every later command failed.
func TestStoreUnsetBackupIsThePreviousFile(t *testing.T) {
	for _, eol := range []string{"\n", "\r\n"} {
		// The shape that corrupted the backup: the member in front keeps an end-of-line comment, the
		// removed one has a comment line of its own, and keeps a comment behind its value.
		const in = "{\n  \"preset\": \"full\", // keep\n  // the locale\n  \"locale\": \"en\", /* mine */\n  \"theme\": {}\n}\n"
		store, cfgPath := newCommentStore(t, withEOL(in, eol))
		if err := store.Unset(false, "", []string{"locale"}); err != nil {
			t.Fatalf("Unset (%q): %v", eol, err)
		}
		assertConfigEq(t, "the undo backup is the previous file ("+eol+")", filepath.Join(filepath.Dir(cfgPath), "config.undo.jsonc"), withEOL(in, eol))
		assertConfigEq(t, "the setting is gone, its comment line with it ("+eol+")", cfgPath,
			withEOL("{\n  \"preset\": \"full\", // keep\n/* mine */\n  \"theme\": {}\n}\n", eol))

		// And what `config undo` gives back loads.
		if err := store.Undo(false, ""); err != nil {
			t.Fatalf("Undo (%q): %v", eol, err)
		}
		assertConfigEq(t, "undo gives the previous file back ("+eol+")", cfgPath, withEOL(in, eol))
		profile, _, err := store.LoadEffective(t.TempDir(), "")
		if err != nil || profile.Locale != "en" {
			t.Fatalf("after undo: locale=%q err=%v, want en and no error", profile.Locale, err)
		}
	}
}

// TestStoreSaveDraftBackupIsThePreviousFile: a Config Studio save that removes a setting writes the
// backup from the bytes that were read, not from the document the save edited.
func TestStoreSaveDraftBackupIsThePreviousFile(t *testing.T) {
	const in = "{\n  \"preset\": \"full\", // keep\n  // the locale\n  \"locale\": \"en\", /* mine */\n  \"theme\": {}\n}\n"
	store, cfgPath := newCommentStore(t, in)
	editable, err := store.LoadEditable(false, "")
	if err != nil {
		t.Fatalf("LoadEditable: %v", err)
	}
	draft := config.CloneProfile(editable.Profile)
	draft.Locale = ""
	if _, err := store.SaveDraft(false, "", editable.Profile, draft, editable.RawSHA256, false); err != nil {
		t.Fatalf("SaveDraft: %v", err)
	}
	if got := undoBackup(t, cfgPath); got != in {
		t.Errorf("the undo backup after a save is not the previous file\n--- want ---\n%s--- got ---\n%s", in, got)
	}
}

// TestStoreSetBackupIsThePreviousFile: the undo backup is the previous file after `config set` as
// well. Set parses a copy, so that whatever an edit does to the bytes a document was parsed from
// can never reach the backup through this path.
func TestStoreSetBackupIsThePreviousFile(t *testing.T) {
	const in = "{\n  \"preset\": \"full\", // keep\n  \"theme\": {}\n}\n"
	store, cfgPath := newCommentStore(t, in)
	if err := store.Set(false, "", map[string]string{"locale": "ja"}); err != nil {
		t.Fatalf("Set: %v", err)
	}
	if got := undoBackup(t, cfgPath); got != in {
		t.Errorf("the undo backup after a set is not the previous file\n--- want ---\n%s--- got ---\n%s", in, got)
	}
}

// TestStoreUnsetRefusesWhereThePointerLeadsNowhere: a root that is not an object, and a name the
// pointer goes through that is written but names no object in any copy, are errors. They used to
// answer success: the file was left as it was, and a setting reported removed that was never there.
func TestStoreUnsetRefusesWhereThePointerLeadsNowhere(t *testing.T) {
	for _, tc := range []struct {
		name, in, key, wantErr string
	}{
		{"an array as the root", "[1, 2]\n", "locale", "the document's root is not a JSON object"},
		{"a scalar as the root", "\"nothing here\"\n", "locale", "the document's root is not a JSON object"},
		{"an ancestor that is not an object", "{\n  \"layout\": 5\n}\n", "layout.rows", "ancestor /layout is not a JSON object"},
		{"the same two levels down", "{\n  \"layout\": {\n    \"narrow\": \"wide\"\n  }\n}\n", "layout.narrow.breakpoint", "ancestor /layout/narrow is not a JSON object"},
		// Every copy of the name is something else: the pointer still leads nowhere.
		{"a name written twice, neither an object", "{\n  \"layout\": 5,\n  \"layout\": \"x\"\n}\n", "layout.rows", "ancestor /layout is not a JSON object"},
	} {
		store, cfgPath := newCommentStore(t, tc.in)
		err := store.Unset(false, "", []string{tc.key})
		if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
			t.Errorf("%s: unset %s: err = %v, want one naming %q", tc.name, tc.key, err, tc.wantErr)
		}
		// Nothing was written, and no backup.
		assertConfigEq(t, tc.name+": the file is untouched", cfgPath, tc.in)
		if _, statErr := os.Stat(filepath.Join(filepath.Dir(cfgPath), "config.undo.jsonc")); !os.IsNotExist(statErr) {
			t.Errorf("%s: an undo backup was written for a command that removed nothing", tc.name)
		}
	}

	// A name of which some copy is an object reaches those copies, as it always did, and a name
	// that is not written at all is not an error: there is nothing to remove, and nothing was.
	store, cfgPath := newCommentStore(t, "{\n  \"layout\": 5,\n  \"layout\": {\n    \"rows\": []\n  }\n}\n")
	if err := store.Unset(false, "", []string{"layout.rows"}); err != nil {
		t.Fatalf("Unset with one object copy: %v", err)
	}
	assertConfigEq(t, "the object copy is edited, the other left", cfgPath, "{\n  \"layout\": 5,\n  \"layout\": {\n  }\n}\n")
	store, cfgPath = newCommentStore(t, "{\n  \"preset\": \"full\"\n}\n")
	if err := store.Unset(false, "", []string{"layout.rows"}); err != nil {
		t.Fatalf("Unset of a name that is not written: %v", err)
	}
	assertConfigEq(t, "a name that is not written is not an error", cfgPath, "{\n  \"preset\": \"full\"\n}\n")
}
