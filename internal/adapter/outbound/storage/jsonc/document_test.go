package jsonc

import (
	"bytes"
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
// travelled inside it (from a backup) as well as the member's own and unrelated comments.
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
	for _, want := range []string{"// header", "// restored line", "// old padding", "/old/other-hud", "// keep", `"padding": 2`} {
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
