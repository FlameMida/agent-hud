package jsonc

import (
	"strings"
	"testing"

	"github.com/tailscale/hujson"
)

// TestLoneCRLineBreaksEditLikeLineFeeds sweeps the document corpus: each line break of a document
// is replaced, one at a time, by a lone "\r", and the wire / unwire round trip and the removal of
// a member are run on it. The edited document has to stay readable, keep every comment the same
// edit keeps on the "\n" spelling of the document, and keep its meaning. Only the layout may
// differ: a blank line in front of a closing brace can come out as one line where the "\n"
// document kept two.
//
// Skipped: a "\n" that closes a line comment, where hujson reads to the next "\n" and a lone "\r"
// would change what the document says; and a "\n" followed by another "\n", where the replacement
// would spell one "\r\n" line break instead of two.
func TestLoneCRLineBreaksEditLikeLineFeeds(t *testing.T) {
	checked, failures := 0, 0
	fail := func(format string, args ...any) {
		failures++
		if failures > 10 {
			if failures == 11 {
				t.Logf("further failures are not printed")
			}
			return
		}
		t.Errorf(format, args...)
	}
	for _, d := range corpusDocs() {
		raw, _ := stripBOM([]byte(d.in))
		src := strings.ReplaceAll(string(raw), "\r\n", "\n")
		inLine := lineCommentsEnd(src)
		refWired, err := SetTopLevelObject([]byte(src), "statusLine", copilotStatusLineValue)
		if err != nil {
			t.Fatalf("wire %q: %v", src, err)
		}
		refBack, err := DeleteTopLevelKey(refWired, "statusLine")
		if err != nil {
			t.Fatalf("unwire %q: %v", src, err)
		}
		refRemoval := map[string]string{}
		for _, key := range []string{"a", "b", "d"} {
			out, ok := removeForSweep(t, src, key)
			if ok && len(lostComments(src, out)) == 0 {
				refRemoval[key] = out
			}
		}
		for i := 0; i < len(src); i++ {
			if src[i] != '\n' || inLine[i] || (i+1 < len(src) && src[i+1] == '\n') {
				continue
			}
			mut := src[:i] + "\r" + src[i+1:]
			checked++
			wired, err := SetTopLevelObject([]byte(mut), "statusLine", copilotStatusLineValue)
			if err != nil {
				fail("wire %q: %v", mut, err)
				continue
			}
			if _, err := hujson.Parse(wired); err != nil {
				fail("wired document unreadable: %q -> %q: %v", mut, wired, err)
			}
			back, err := DeleteTopLevelKey(wired, "statusLine")
			if err != nil {
				fail("unwire %q: %v", mut, err)
				continue
			}
			if _, err := hujson.Parse(back); err != nil {
				fail("unwired document unreadable: %q -> %q: %v", mut, back, err)
			}
			if string(refBack) == src {
				if lost := lostComments(src, toLineFeeds(string(back))); len(lost) > 0 {
					fail("round trip loses %q: %q -> %q", lost, mut, back)
				}
			}
			for key, ref := range refRemoval {
				out, ok := removeForSweep(t, mut, key)
				if !ok {
					fail("remove %q /%s did nothing", mut, key)
					continue
				}
				if _, err := hujson.Parse([]byte(out)); err != nil {
					fail("removal output unreadable: %q /%s -> %q: %v", mut, key, out, err)
				}
				if lost := lostComments(ref, toLineFeeds(out)); len(lost) > 0 {
					fail("remove /%s loses %q: %q -> %q (the \\n document keeps them: %q)", key, lost, mut, out, ref)
				}
				if err := removalPreservesMeaning([]byte(mut), []byte(out), []string{"/" + key}); err != nil {
					fail("remove /%s changes meaning: %q -> %q: %v", key, mut, out, err)
				}
			}
		}
	}
	if checked < 50_000 {
		t.Fatalf("compared %d documents, want at least 50,000: the corpus shrank", checked)
	}
	t.Logf("compared %d edited documents", checked)
}

// lineCommentsEnd marks every "\n" that ends a line comment: hujson reads a line comment to the
// next "\n", so a lone "\r" inside one does not end the comment and the document would say
// something else.
func lineCommentsEnd(s string) []bool {
	out := make([]bool, len(s))
	inLine, inBlock := false, false
	for i := 0; i < len(s); i++ {
		switch {
		case inLine:
			if s[i] == '\n' {
				out[i] = true
				inLine = false
			}
		case inBlock:
			if strings.HasPrefix(s[i:], "*/") {
				inBlock, i = false, i+1
			}
		case strings.HasPrefix(s[i:], "//"):
			inLine, i = true, i+1
		case strings.HasPrefix(s[i:], "/*"):
			inBlock, i = true, i+1
		case s[i] == '"':
			for i++; i < len(s) && s[i] != '"'; i++ {
				if s[i] == '\\' {
					i++
				}
			}
		}
	}
	return out
}

// removeForSweep removes a top-level member by name; false when the document has no such member.
func removeForSweep(t *testing.T, s, key string) (string, bool) {
	t.Helper()
	parsed, err := Parse([]byte(s))
	if err != nil {
		t.Fatalf("parse %q: %v", s, err)
	}
	obj, ok := parsed.Value.(*hujson.Object)
	if !ok || firstMember(obj, key) < 0 {
		return "", false
	}
	removed, _, err := removePointerReporting(&parsed, "/"+key)
	if err != nil || !removed {
		t.Fatalf("remove %q /%s: %v", s, key, err)
	}
	return parsed.String(), true
}

// lostComments lists the comments of a that b no longer holds.
func lostComments(a, b string) []string {
	var lost []string
	for _, c := range allComments(a) {
		if strings.Count(b, c) < strings.Count(a, c) {
			lost = append(lost, c)
		}
	}
	return lost
}

// allComments lists the comments of a document as they are spelled.
func allComments(s string) []string {
	var out []string
	for i := 0; i < len(s); {
		switch {
		case strings.HasPrefix(s[i:], "//"):
			j := indexLineBreak(s[i:])
			if j < 0 {
				out, i = append(out, s[i:]), len(s)
			} else {
				out, i = append(out, s[i:i+j]), i+j
			}
		case strings.HasPrefix(s[i:], "/*"):
			j := strings.Index(s[i+2:], "*/")
			if j < 0 {
				return out
			}
			out, i = append(out, s[i:i+2+j+2]), i+2+j+2
		default:
			i++
		}
	}
	return out
}
