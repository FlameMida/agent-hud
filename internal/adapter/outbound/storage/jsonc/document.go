package jsonc

import (
	"bytes"
	"encoding/json"
	"fmt"
	"reflect"
	"strconv"
	"strings"

	"github.com/tailscale/hujson"
)

// utf8BOM is the byte-order mark Windows PowerShell (Out-File / Set-Content -Encoding UTF8) puts in
// front of a UTF-8 file. Hosts read such a file fine; hujson rejects it, so every entry point here
// strips it before parsing and writes it back so the host keeps reading the file.
var utf8BOM = []byte{0xEF, 0xBB, 0xBF}

// SetTopLevelObject sets obj[key] = value in a JSONC document, preserving every comment and the
// layout of unrelated members. An empty document is treated as `{}`. It is used by the host
// settings wiring for hosts whose settings file may contain comments (e.g. Copilot CLI).
// When the key appears more than once the LAST member is replaced, because that is the one a JSON
// reader honors. Inserted text uses the document's own line ending.
// The input buffer is never mutated (hujson aliases the bytes it parses).
func SetTopLevelObject(raw []byte, key string, value any) ([]byte, error) {
	src, bom := stripBOM(bytes.Clone(raw))
	if len(strings.TrimSpace(string(src))) == 0 {
		src = []byte("{}")
	}
	doc, err := Parse(src)
	if err != nil {
		return nil, err
	}
	if _, ok := doc.Value.(*hujson.Object); !ok {
		return nil, fmt.Errorf("settings root is not a JSON object")
	}
	eol := lineEnding(&doc)
	if err := setPointerLossless(&doc, "/"+key, value); err != nil {
		return nil, err
	}
	return withBOM([]byte(ensureFinalNewline(doc.String(), eol)), bom), nil
}

// SetTopLevelValue sets obj[key] = rawValue where rawValue is an already-encoded JSON(HuJSON)
// value (as produced by hujson.Value.Pack), so comments carried inside it are preserved. It is
// the transplant counterpart of SetTopLevelObject.
//
// When the key already exists only the value of the LAST member named key is swapped. The member
// keeps its leading and trailing comments as they are now: wire put agent-hud's value into this
// very member and left the backed-up member's lead in place, so whatever stands in front of the
// entry is either that lead or something written there since. Neither is rewritten from the
// backup, and leadComment is not used.
//
// When the key is added, leadComment (the backed-up member's lead, as hujson keeps it on the
// name) is placed on line(s) of its own right before the new member, indented like it. A lead
// that is only whitespace, or that holds nothing but a comment on the line in front of the
// member's own first line (the source document's note on its opening brace, a comment behind the
// previous member's comma), is the layout of that document rather than the member's comment, and
// is ignored so nothing of another document's layout is re-created here. That holds whether or
// not a line break separates that line from the member's own first line: only comments written on
// lines of their own, between the two, are the member's.
// The input buffer is never mutated.
func SetTopLevelValue(raw []byte, key string, rawValue []byte, leadComment string) ([]byte, error) {
	src, bom := stripBOM(bytes.Clone(raw))
	if len(strings.TrimSpace(string(src))) == 0 {
		src = []byte("{}")
	}
	doc, err := Parse(src)
	if err != nil {
		return nil, err
	}
	obj, ok := doc.Value.(*hujson.Object)
	if !ok {
		return nil, fmt.Errorf("settings root is not a JSON object")
	}
	parsed, err := hujson.Parse(bytes.Clone(rawValue))
	if err != nil {
		return nil, fmt.Errorf("value for %q: %w", key, err)
	}
	quotedKey, err := json.Marshal(key)
	if err != nil {
		return nil, err
	}
	eol := lineEnding(&doc)
	useLineEnding(&parsed, eol)
	lead := normaliseLead(leadComment, eol)

	if i := lastMember(obj, key); i >= 0 {
		// Swap only the value; the member keeps its place, its lead and its trailing comments. The
		// lead is not the backup's to write: writing it here reverted a comment the user had edited
		// since the wire, deleted one they had added in front of it, and moved the object's note on
		// the opening brace line onto a line of its own (see the doc comment).
		obj.Members[i].Value.Value = parsed.Value
		return withBOM([]byte(ensureFinalNewline(doc.String(), eol)), bom), nil
	}

	// Append. hujson parks the last member's end-of-line comment in Object.AfterExtra, so hand it
	// back to the member it annotates first: left there it would be re-emitted after the new entry,
	// labeling it, and vanish with it on a later removal. Everything else that sits in front of
	// the closing brace (comments, blank lines) stays exactly where it is. A trailing comma moves to
	// the member appended last, so the document keeps its style.
	comma := inheritedComma(obj)
	header := takeBraceLineComment(obj, eol)
	peelEndOfLineComment(obj)
	nameLead := eol + "  "
	if lead != "" {
		nameLead = eol + leadBlock(lead, eol)
	}
	obj.Members = append(obj.Members, hujson.ObjectMember{
		Name:  hujson.Value{BeforeExtra: hujson.Extra(header + nameLead), Value: hujson.Literal(quotedKey)},
		Value: hujson.Value{BeforeExtra: hujson.Extra(" "), Value: parsed.Value, AfterExtra: comma},
	})
	ensureClosingNewline(obj, eol)
	return withBOM([]byte(ensureFinalNewline(doc.String(), eol)), bom), nil
}

// inheritedComma returns the AfterExtra for a member about to be appended to obj: when the last
// member is followed by a comma, the new last member carries it on. hujson spells a trailing comma
// as a non-nil, empty AfterExtra, and Pack writes the comma behind a member's AfterExtra, so the
// comma would otherwise be lost, and a setting added and removed again would not leave a document
// written with trailing commas as it was. It must be read before peelEndOfLineComment, which makes
// the AfterExtra non-nil itself.
func inheritedComma(obj *hujson.Object) hujson.Extra {
	if len(obj.Members) > 0 && obj.Members[len(obj.Members)-1].Value.AfterExtra != nil {
		return hujson.Extra{}
	}
	return nil
}

// DeleteTopLevelKey removes obj[key] from a JSONC document. EVERY member named key goes, not just
// the first: the reader honors the last duplicate, so removing only the first would drop a
// third-party entry, keep agent-hud's and still succeed.
//
// Comment ownership is stated in full on removeMember. In short: a removed member takes the
// comments that introduce it and what is written on its own line; every other comment stays,
// including the one an earlier append moved onto the member in front of agent-hud's entry (it is
// put back where the parser keeps it), so wire followed by unwire returns the user's document byte
// for byte.
// Removing an absent key changes nothing but the final line break the function always ensures. The
// input buffer is never mutated.
//
// The result is checked before it is returned: it must parse, and must read as the same JSON
// value as the input without the key. hujson moves comments around by where they are written,
// and a removal that broke the document, or changed what another setting means, is an error
// rather than a file.
func DeleteTopLevelKey(raw []byte, key string) ([]byte, error) {
	out, err := deleteTopLevelWhere(raw, key, nil)
	if err != nil {
		return nil, err
	}
	if err := removalPreservesMeaning(stripBOMClone(raw), out, []string{"/" + escapeJSONPointerToken(key)}); err != nil {
		return nil, err
	}
	return out, nil
}

// DeleteTopLevelKeyMatching removes every member named key whose packed value makes drop report
// true, with the comment rules and the checks of DeleteTopLevelKey. It only selects which members
// go: a member named key that drop lets stay is not touched.
func DeleteTopLevelKeyMatching(raw []byte, key string, drop func(packedValue []byte) bool) ([]byte, error) {
	if drop == nil {
		return nil, fmt.Errorf("DeleteTopLevelKeyMatching needs a predicate")
	}
	return deleteTopLevelWhere(raw, key, func(v *hujson.Value) bool { return drop(v.Pack()) })
}

func stripBOMClone(raw []byte) []byte {
	src, _ := stripBOM(bytes.Clone(raw))
	return src
}

// deleteTopLevelWhere removes every member named key that drop lets go (all of them when drop is
// nil) from the document's root object.
func deleteTopLevelWhere(raw []byte, key string, drop func(*hujson.Value) bool) ([]byte, error) {
	src, bom := stripBOM(bytes.Clone(raw))
	doc, err := Parse(src)
	if err != nil {
		return nil, err
	}
	obj, ok := doc.Value.(*hujson.Object)
	if !ok {
		return nil, fmt.Errorf("settings root is not a JSON object")
	}
	eol := lineEnding(&doc)
	if firstMemberWhere(obj, key, drop) >= 0 {
		if err := removeMembers(obj, key, drop); err != nil {
			return nil, err
		}
	}
	out := []byte(ensureFinalNewline(doc.String(), eol))
	if _, pErr := Parse(out); pErr != nil {
		return nil, fmt.Errorf("internal error: removing %q would leave a document that does not parse: %w", key, pErr)
	}
	return withBOM(out, bom), nil
}

// removalPreservesMeaning reports an error unless after reads as the same JSON value as before
// with the members at pointers (JSON pointers such as "/layout/rows") removed. It is the last
// line of defense of every removal: comments may move, whitespace may settle, but what the
// document says about every other setting must not change, and a document that no longer reads
// must never reach the user's file. Numbers are compared as written.
func removalPreservesMeaning(before, after []byte, pointers []string) error {
	what := strings.Join(pointers, ", ")
	want, ok := decodeVerbatimJSONC(before)
	if !ok {
		return fmt.Errorf("internal error: the document does not read as JSON before %s is removed", what)
	}
	for _, ptr := range pointers {
		tokens := splitJSONPointer(ptr)
		node := want
		for i, tok := range tokens {
			obj, ok := node.(map[string]any)
			if !ok {
				break
			}
			if i == len(tokens)-1 {
				delete(obj, tok)
				break
			}
			node = obj[tok]
		}
	}
	got, ok := decodeVerbatimJSONC(after)
	if !ok {
		return fmt.Errorf("internal error: removing %s would leave a document that does not read as JSON; nothing was written", what)
	}
	if !reflect.DeepEqual(want, got) {
		return fmt.Errorf("internal error: removing %s would change what the document means; nothing was written", what)
	}
	return nil
}

func removePointer(doc *hujson.Value, ptr string) (bool, error) {
	removed, _, err := removePointerReporting(doc, ptr)
	return removed, err
}

// removePointerReporting is removePointer, and names the objects it took out besides the setting
// itself: those the removal left without a member and without a comment of their own (an object
// that was only there for the setting goes with it), as JSON pointers, the innermost first. A
// caller that checks what a removal means needs them, since such an object is gone from the
// document.
func removePointerReporting(doc *hujson.Value, ptr string) (removed bool, pruned []string, err error) {
	tokens := splitJSONPointer(ptr)
	if len(tokens) == 0 {
		return false, nil, fmt.Errorf("cannot remove the document root")
	}
	root, ok := doc.Value.(*hujson.Object)
	if !ok {
		return false, nil, fmt.Errorf("cannot remove %s: the document's root is not a JSON object", ptr)
	}
	return removeWithin(root, tokens, "", ptr, true)
}

// removeWithin removes the member the last token of tokens names from every object that the tokens
// before it reach inside obj. prefix is the JSON pointer of obj itself ("" for the root), ptr the
// whole pointer being removed, as the error of a non-object ancestor spells it, and sole tells
// whether obj is reached through names that no other member of their object shares, from the root
// down, so that its pointer names that one object and no copy of it.
//
// A name the pointer goes through that is written, and of which no copy is an object, is an error:
// the pointer leads nowhere, and to answer success would report a setting removed that was never
// there to remove. (A name that is not written at all is not an error: there is nothing to remove,
// and nothing was. A name of which some copies are objects reaches those, as it always did.)
//
// Removing from a nested object replaces that object's members only, so obj's members are not
// moved under the loop, except where an object is taken out here: the loop then goes back one
// step, to the member that took its place.
//
// An object the removal has left without a member goes with the setting when it keeps no comment,
// when no other member of obj shares its name, and when obj itself is reached through such names
// alone: `config set layout.horizontalPadding 2` into a file that has no "layout" creates that
// object for the setting alone, and `config unset` of the setting must leave the file as it was
// instead of `"layout": {}`. An object that keeps a comment stays, comment and all, whoever wrote
// it. So does one behind a duplicated name, its own or one above it: taking out the last of two
// objects would make the copy in front of it the one a reader honors, and a setting that was
// shadowed would take effect; and what a shadowed copy holds is not for the removal to judge.
func removeWithin(obj *hujson.Object, tokens []string, prefix string, ptr string, sole bool) (removed bool, pruned []string, err error) {
	if len(tokens) == 1 {
		if firstMemberWhere(obj, tokens[0], nil) < 0 {
			return false, nil, nil
		}
		return true, nil, removeMembers(obj, tokens[0], nil)
	}
	// The name may be written more than once, and only some copies of it may be objects; a reader
	// honors the last copy whole, or merges them, so the pointer reaches every copy that is one.
	// It is an error only when the name is written and no copy of it is an object.
	if firstMember(obj, tokens[0]) >= 0 && firstObjectMember(obj, tokens[0]) < 0 {
		return false, nil, fmt.Errorf("cannot remove %s: ancestor %s is not a JSON object", ptr, prefix+"/"+escapeJSONPointerToken(tokens[0]))
	}
	for i := 0; i < len(obj.Members); i++ {
		if lit, ok := obj.Members[i].Name.Value.(hujson.Literal); !ok || lit.String() != tokens[0] {
			continue
		}
		here := prefix + "/" + escapeJSONPointerToken(tokens[0])
		child, ok := obj.Members[i].Value.Value.(*hujson.Object)
		if !ok {
			continue
		}
		only := firstMember(obj, tokens[0]) == i && lastMember(obj, tokens[0]) == i
		r, p, err := removeWithin(child, tokens[1:], here, ptr, sole && only)
		if err != nil {
			return false, nil, err
		}
		removed = removed || r
		pruned = append(pruned, p...)
		if !r || len(child.Members) > 0 || !sole || !only || memberHoldsAComment(obj, i) {
			continue
		}
		if err := removeOneMember(obj, i); err != nil {
			return false, nil, err
		}
		pruned = append(pruned, here)
		i--
	}
	return removed, pruned, nil
}

// memberHoldsAComment reports whether a comment of its own is written with member i of obj: on a
// line in front of it, between its name and value, inside its value, behind it, or on its line
// when it is the last member (the parser keeps such a comment in the object's tail). A comment the
// object keeps on its opening brace, or the member in front on its own line, is not the member's:
// the removal rules leave the first with the object and hand the second back to the member it
// describes, so neither keeps an emptied object here.
func memberHoldsAComment(obj *hujson.Object, i int) bool {
	if ownLeadComment(obj, i) != "" {
		return true
	}
	m := &obj.Members[i]
	if hasComment(string(m.Value.BeforeExtra)) || hasComment(string(m.Value.AfterExtra)) {
		return true
	}
	switch c := m.Value.Value.(type) {
	case *hujson.Object:
		if hasComment(string(c.AfterExtra)) {
			return true
		}
		for j := range c.Members {
			if memberHoldsAComment(c, j) {
				return true
			}
		}
	case *hujson.Array:
		if hasComment(string(c.AfterExtra)) {
			return true
		}
	}
	return i == len(obj.Members)-1 && hasComment(endOfLinePrefix(string(obj.AfterExtra)))
}

// ownLeadComment returns the comment lines a member has in front of it on lines of their own: a
// comment written on the line before its own first line (the object's note on its opening brace,
// the end of the previous member's line) is left out of it. The result is "" when there is none.
func ownLeadComment(obj *hujson.Object, i int) string {
	lead := string(obj.Members[i].Name.BeforeExtra)
	if h, _, ok := braceLineComment(lead); ok {
		lead = lead[len(h):]
	}
	return normaliseLead(lead, lineEnding(&hujson.Value{Value: obj}))
}

// removeOneMember takes obj.Members[idx] out alone, by the rules of removeMember, and finishes
// as removeMembers does when the member was the last one: an end-of-line comment an earlier append
// moved onto it goes back to the object's tail, and a trailing comma stays with the document.
func removeOneMember(obj *hujson.Object, idx int) error {
	key := ""
	if lit, ok := obj.Members[idx].Name.Value.(hujson.Literal); ok {
		key = lit.String()
	}
	removedLast := idx == len(obj.Members)-1
	lastHadComma := removedLast && obj.Members[idx].Value.AfterExtra != nil
	behindOwnLine, err := removeMember(obj, idx, key)
	if err != nil {
		return err
	}
	if removedLast && !behindOwnLine {
		foldEndOfLineComment(obj)
		if lastHadComma {
			carryTrailingComma(obj)
		}
	}
	return nil
}

// removeMembers removes every member of obj named key that drop lets go (every one when drop is
// nil). The member is addressed by name inside obj itself, so the same rules apply to a nested
// object as to the document root.
func removeMembers(obj *hujson.Object, key string, drop func(*hujson.Value) bool) error {
	// hujson's "remove" takes the first match; repeat until no member named key is left.
	removedLast, commaBehindOwnLine := false, false
	var lastHadComma bool
	for idx := firstMemberWhere(obj, key, drop); idx >= 0; idx = firstMemberWhere(obj, key, drop) {
		removedLast = idx == len(obj.Members)-1
		if removedLast {
			lastHadComma = obj.Members[idx].Value.AfterExtra != nil
		}
		behindOwnLine, err := removeMember(obj, idx, key)
		if err != nil {
			return err
		}
		commaBehindOwnLine = behindOwnLine
	}
	if removedLast && !commaBehindOwnLine {
		foldEndOfLineComment(obj)
		if lastHadComma {
			// The comma in front of the closing brace stays with the document: the member that is
			// last now carries it, as it did before anything was appended behind it.
			carryTrailingComma(obj)
		}
	}
	return nil
}

// carryTrailingComma gives the last member the trailing-comma flag, unless it already keeps
// something behind its value (which implies the comma).
func carryTrailingComma(obj *hujson.Object) {
	if len(obj.Members) > 0 && obj.Members[len(obj.Members)-1].Value.AfterExtra == nil {
		obj.Members[len(obj.Members)-1].Value.AfterExtra = hujson.Extra{}
	}
}

// removeMember applies hujson's JSON-Patch "remove" to obj.Members[idx]. hujson decides where the
// comments around a removed member go: the block that introduces it travels with it, and so does
// what is written on its own line after it (an end-of-line comment, a comment it keeps in front of
// its comma). Both describe a setting that no longer exists.
//
// Everything else in the extra that follows the member is taken out of hujson's way and put back
// once the member is gone, because hujson is far too generous in what it hands to a removed member:
// the comments at the top of the following extra, up to the first blank line, all travel with it
// and are dropped. That would take along the next member's own comments and the object's tail (a
// footer note in front of the closing brace, comment lines followed by a blank line), none of
// which describe the removed setting. Only the first line of that extra, the removed member's own,
// is left to hujson.
//
// More things are kept explicitly:
//
//   - the comment an object kept on the line of its opening brace before it had any member, which
//     the first member carries in front of its name (takeBraceLineComment);
//   - an end-of-line comment that an earlier append moved onto the member in front of it: it stays
//     with that member, and removeMembers folds it back once the appended member is gone;
//   - the '\r' of a "\r\n" line break: to keep the line break after what it strips, hujson always
//     steps back a single byte, which leaves a lone "\n" in a "\r\n" document;
//   - a block comment written behind the comma of the member in front (`"a": 1, /* keep */` on
//     its own line in front of the removed member), which hujson takes along as if it introduced
//     the removed member.
//
// A comment on the line of the member in FRONT of the removed one (`"a": 1, // keep`), which hujson
// moves behind the removed member, is written back where the user had it (settleForwardedComment).
//
// What is left behind has the layout the document had. A member that had a line of its own and is
// followed on that line hands the line to what follows: the next member starts where the removed
// one did. The spaces or tabs at the end of the removed member's line stay with the line, and so
// do the lines between that line and the document's trailing comma, when there is one
// (putBackCommaLine).
//
// The boolean reports that the trailing comma was written on a line behind the removed member's
// own: putBackCommaLine has put it back where it was, and there is nothing left for removeMembers
// to fold over or carry.
func removeMember(obj *hujson.Object, idx int, key string) (commaBehindOwnLine bool, err error) {
	nextIsMember := idx+1 < len(obj.Members)

	var header string
	var headerIsLineComment bool
	// The line ending of the line the object's note stands on, taken while the member that carries
	// it is still there: once that member is gone the object may hold no "\r\n" at all, and the
	// line break that ends the note would be written as a bare "\n" (attachBraceLineComment).
	var headerEOL string
	if idx == 0 {
		before := string(obj.Members[idx].Name.BeforeExtra)
		if h, isLine, ok := braceLineComment(before); ok {
			header, headerIsLineComment = h, isLine
			rest := before[len(h):]
			headerEOL = leadingLineBreak(rest)
			obj.Members[idx].Name.BeforeExtra = hujson.Extra(rest)
		}
	}
	lead := string(obj.Members[idx].Name.BeforeExtra)

	// What is written on the line in front of the member's own first line belongs to the member
	// before it, behind its comma (`"a": 1, /* keep */`). hujson hands a line comment there to
	// whatever follows the removed member by itself, but takes a block comment along as if it
	// introduced the removed member, and it is gone. It is taken out of the lead here and written
	// back behind that comma once the member is gone.
	var carried string
	if idx > 0 {
		if head := endOfLinePrefix(lead); hasComment(head) && !strings.HasPrefix(strings.TrimLeft(head, " \t"), "//") {
			carried = head
			lead = lead[len(head):]
			obj.Members[idx].Name.BeforeExtra = hujson.Extra(lead)
		}
	}

	// The extra hujson re-slices is the one after the removed member. Only its first line, the
	// removed member's own, stays; the rest is put back once the member is gone.
	following := &obj.AfterExtra
	if nextIsMember {
		following = &obj.Members[idx+1].Name.BeforeExtra
	}
	// A trailing comma may be written on a line behind the last member's own, with blank lines or
	// comment lines in front of it. What stands between the member's own line and that comma is
	// kept on the member itself (the parser hands the rest to the object only when there is no
	// comma), and hujson drops a removed member's extra whole: the lines would go with the member
	// and the comma with them. They are taken off the member here, so that hujson sees its own
	// line only, and written back behind the comma's line once the member is gone.
	var behind, commaLine string
	if !nextIsMember && obj.Members[idx].Value.AfterExtra != nil {
		if own := string(obj.Members[idx].Value.AfterExtra); endOfLinePrefix(own) != own {
			ownLine := endOfLinePrefix(own)
			behind, commaLine = own[len(ownLine):], string(obj.AfterExtra)
			commaBehindOwnLine = true
			obj.Members[idx].Value.AfterExtra = nil
			obj.AfterExtra = hujson.Extra(withoutOwnLineComment(ownLine))
		}
	}
	whole := string(*following)
	firstLine := endOfLinePrefix(whole)
	rest := whole[len(firstLine):]
	if !nextIsMember && !commaBehindOwnLine {
		// The last member's line ends at the first line break of the object's tail, and whatever is
		// written on it describes that member. hujson takes a line comment along by itself, but
		// leaves an inline block comment in the tail, where it ends up behind the member in front
		// and labels a setting that still exists. Only the line break is left for it to pass on.
		firstLine = withoutOwnLineComment(firstLine)
	}
	*following = hujson.Extra(firstLine)

	// hujson.Patch resolves the path against the value it is called on, so the object itself
	// serves as the root and the member is addressed by its name alone.
	patch, err := removalPatch(obj, idx, key)
	if err != nil {
		return false, err
	}
	root := hujson.Value{Value: obj}
	if err := root.Patch(patch); err != nil {
		return false, err
	}

	// The members moved down one slot, so the extra that followed the removed one now precedes the
	// member at idx; it must be looked up again, the slice was shifted in place.
	touched := &obj.AfterExtra
	if nextIsMember {
		touched = &obj.Members[idx].Name.BeforeExtra
	}
	after := restoreDroppedCR(string(*touched), firstLine)
	if !nextIsMember && keepsLineEnd(after, firstLine) {
		// The spaces or tabs between the removed member's value and the line break that ended its
		// line are the line's, not the member's: hujson steps back over a whitespace-only line
		// and keeps the line break alone. They are put back here, where nothing else is
		// forwarded in front of them.
		after = firstLine[:len(firstLine)-len(after)] + after
	}
	// A member that had a line of its own and is followed on that line hands the line to what
	// follows: the next member takes its place at the start of the line, instead of hanging behind
	// the comma with the indentation of a line that no longer exists. (A line comment the object
	// keeps on its opening brace is written in front of that member further down; without the line
	// break the comment would run over the member and swallow it.)
	handsOver := nextIsMember && strings.Trim(firstLine, " \t\r") == "" && indexLineBreak(firstLine) < 0 &&
		strings.Trim(after, " \t\r\n") == "" && lastLineStart(lead) != ""
	settleForwardedComment(obj, touched, after, lead, firstLine, rest, !nextIsMember)
	if handsOver {
		*touched = hujson.Extra(lastLineStart(lead) + rest)
	} else if nextIsMember && header != "" && indexLineBreak(firstLine) < 0 && indexLineBreak(after) < 0 &&
		hasComment(after) && strings.TrimLeft(after, " \t") == strings.TrimLeft(firstLine, " \t") && lastLineStart(lead) != "" {
		// The removed member had a line of its own behind the object's note on the brace line, and
		// the next member continues on that line behind a comment of its own (`{ // note\n  "a": 1,
		// /* keep */ "b": 2 }` with a removed). The line break that ends the note is written in front
		// of the next member (attachBraceLineComment); the removed member's indentation goes with
		// the line it hands over, so that the comment stays where the user wrote it.
		*touched = hujson.Extra(strings.TrimLeft(lastLineStart(lead), "\r\n") + strings.TrimLeft(after, " \t") + rest)
	}
	if carried != "" {
		if strings.Trim(string(*touched), " \t\r\n") == "" {
			// Nothing else was forwarded: what is left is the end of the removed member's own line.
			// A member that continues on that line keeps the line's indentation.
			*touched = hujson.Extra(rest)
			if nextIsMember && indexLineBreak(firstLine) < 0 {
				*touched = hujson.Extra(lastLineStart(lead))
			}
		}
		*touched = hujson.Extra(carried + string(*touched))
		if !nextIsMember && !commaBehindOwnLine {
			// The comment now stands between the previous member and the closing brace, where the
			// document may have had its trailing comma: the member gets it back.
			carryTrailingComma(obj)
		}
	}
	if commaBehindOwnLine {
		// The object's tail is now the end of the removed member's own line, with the comment
		// carried from the lead in front of it. The comma and what stood behind it go back.
		putBackCommaLine(obj, string(*touched), behind, commaLine)
	}

	if header != "" {
		attachBraceLineComment(obj, header, headerIsLineComment, headerEOL)
	}
	return commaBehindOwnLine, nil
}

// putBackCommaLine finishes the removal of the last member when its trailing comma was written on
// a line behind its own: behind are the lines that stood between the member's own line and the
// comma, commaLine what follows the comma up to the closing brace, and front is what the object's
// tail holds now, the end of the removed member's own line with the comment carried over from its
// lead in front of it. The lines in front of the comma are the document's and stay.
//
// How the comma comes back depends on the member that is last now. Hujson writes a member's comma
// right behind what it keeps behind its value, so a member with nothing there (a plain `"a": 1,`)
// takes the lines in front of its comma: the comma stays on the line the document had it on. A
// member that keeps something there has a comma of its own, `"a": 1 // c` newline `,`; it is left
// as it is, the lines go in front of the closing brace, and the comma that was goes with the line
// break that ended its line. An object that has no member left cannot carry a comma either: the
// lines stay, the comma's line break goes.
func putBackCommaLine(obj *hujson.Object, front, behind, commaLine string) {
	eol := lineEnding(&hujson.Value{Value: obj})
	if n := len(obj.Members); n > 0 {
		last := &obj.Members[n-1].Value
		if last.AfterExtra == nil {
			last.AfterExtra = hujson.Extra(front + behind)
			obj.AfterExtra = hujson.Extra(commaLine)
			return
		}
		if strings.Trim(front, " \t\r\n") == "" {
			// The end of the removed member's own line goes with the member. The comma of the
			// member in front is written behind what it keeps and needs a line break of its own.
			front = eol
		}
	}
	obj.AfterExtra = hujson.Extra(front + behind + strings.TrimPrefix(commaLine, eol))
}

// removalPatch is the JSON-Patch operation that removes obj.Members[idx] and no other member.
// hujson's "remove" takes the first member that carries the name in the path, which is another
// member than the one at idx when only some copies of a name go. Such a member is given a name of
// its own for the moment of the removal; it is gone afterwards, so the name is never written.
func removalPatch(obj *hujson.Object, idx int, key string) ([]byte, error) {
	name := key
	if idx != firstMember(obj, key) {
		base := "\x00agent-hud removes:" + key
		for name = base; name == key || firstMember(obj, name) >= 0; name = base + "#" + strconv.Itoa(len(name)) {
			if len(name) > len(base)+20 {
				return nil, fmt.Errorf("internal error: no free name for the member being removed")
			}
		}
		obj.Members[idx].Name.Value = hujson.Literal(mustQuoteJSON(name))
	}
	return json.Marshal([]map[string]string{{"op": "remove", "path": "/" + escapeJSONPointerToken(name)}})
}

func mustQuoteJSON(s string) []byte {
	quoted, err := json.Marshal(s)
	if err != nil {
		panic(err)
	}
	return quoted
}

// lastLineStart returns the part of lead from its last line break on (the indentation of the line
// the member is written on), or "" when lead holds no line break.
func lastLineStart(lead string) string {
	i := lastIndexLineBreak(lead)
	if i < 0 {
		return ""
	}
	return lead[i:]
}

// withoutOwnLineComment returns the line break that ends firstLine when a comment stands in front
// of it on the same line, and firstLine itself when the line holds whitespace only. The line
// break is kept: what follows it is another line and stays where it is.
func withoutOwnLineComment(firstLine string) string {
	eol := trailingLineBreak(firstLine)
	if hasComment(strings.TrimSuffix(firstLine, eol)) {
		return eol
	}
	return firstLine
}

// settleForwardedComment finishes the extra that follows a removed member (touched) when the removed
// member was not the first one and its lead began on the previous member's line with a line comment
// (`"a": 1, // keep` followed by the removed member). That comment describes the previous member,
// and hujson (removeAt in patch.go) moves it, with the indentation of the removed line, in front of
// whatever follows the removed member. Without this it would end up in front of the closing brace
// as `"a": 1 // keep\n  }`: the comma gone, the indentation of a line that no longer exists kept.
//
// It is written back the way the user had it. In front of the closing brace the previous member
// gets its comma back: Pack writes the comma behind a member's AfterExtra, so the member is given
// the trailing-comma flag, which is how hujson spells `{"a": 1, // keep\n}`. In front of the next
// member the indentation is dropped when a line break follows, so no whitespace-only line is left.
//
// lead is the removed member's lead as hujson saw it. after is the extra after the patch and
// firstLine the same extra before it, reduced to the member's own last line: of that line hujson
// takes a line comment with the member and the leading whitespace of anything else, which is what
// tells the forwarded block (a prefix of lead) apart from what was there all along.
func settleForwardedComment(obj *hujson.Object, touched *hujson.Extra, after, lead, firstLine, rest string, last bool) {
	tail := strings.TrimLeft(firstLine, " \t\r\n")
	if strings.HasPrefix(tail, "//") {
		tail = ""
	}
	n := len(after) - len(tail)
	if n <= 0 || n > len(lead) || after[:n] != lead[:n] || !hasComment(after[:n]) {
		*touched = hujson.Extra(after + rest)
		if strings.Trim(firstLine, " \t\r\n") == "" && strings.Trim(after, " \t\r\n") == "" && after != firstLine {
			// A first line of whitespace only is the removed member's own line break, and hujson
			// keeps one byte of it: the spaces or tabs in front of the line break would be lost.
			*touched = hujson.Extra(firstLine + rest)
		}
		return
	}
	forwarded, follows := after[:n], after[n:]+rest
	behindIndent := strings.TrimLeft(follows, " \t")
	switch {
	case startsWithLineBreak(behindIndent):
		forwarded = strings.TrimRight(forwarded, " \t")
	case behindIndent == "" && (follows != "" || last):
		// Only horizontal whitespace is left: the next member's own indentation, or none at all
		// in front of the closing brace. The removed line's indentation is not needed.
		forwarded = strings.TrimRight(forwarded, " \t")
	case hasComment(behindIndent):
		// What follows starts with a comment of the next member's own, on a line of its own behind
		// the line break of the forwarded one: the removed member's indentation in front of that
		// line break would double the indentation of that comment line.
		forwarded = strings.TrimRight(forwarded, " \t")
	}
	*touched = hujson.Extra(forwarded + follows)
	if last {
		carryTrailingComma(obj)
	}
}

// keepsLineEnd reports whether after is firstLine without the horizontal whitespace in front of
// its line break, and nothing else: a line of whitespace only (`"a": 1 \n`) whose first line
// hujson reduced to the line break, or a tail that was all indentation (`{  \n`) of which only
// the break is left. A line that holds a comment is not one: what is left of it is dealt with as
// that comment.
func keepsLineEnd(after, firstLine string) bool {
	k := len(firstLine) - len(after)
	return k > 0 && k < len(firstLine) && after == firstLine[k:] && lineBreakLen(firstLine[k:]) == 1 &&
		!hasComment(firstLine) && strings.Trim(firstLine[:k], " \t") == ""
}

// restoreDroppedCR undoes the one byte hujson takes too many. To keep the line break after the
// comments it strips, extractTrailingcomments always steps back a single byte; in a "\r\n"
// document the '\r' has already gone with the comment, which leaves a lone "\n". after is what
// is left of firstLine, and the '\r' is put back only when exactly that happened.
func restoreDroppedCR(after, firstLine string) string {
	if k := len(firstLine) - len(after); k > 0 && k < len(firstLine) &&
		after == firstLine[k:] && firstLine[k] == '\n' && firstLine[k-1] == '\r' {
		return "\r" + after
	}
	return after
}

// attachBraceLineComment puts a comment that the object kept on the line of its opening brace
// back where the reader sees it as the object's own: in front of whichever member is first now,
// or, when no member is left, in front of the closing brace again. A line comment must be ended
// by a line break before the brace follows, a block comment is followed by a space, as in
// `{ /* file note */ }`.
func attachBraceLineComment(obj *hujson.Object, header string, isLineComment bool, eol string) {
	tail := string(obj.AfterExtra)
	if eol == "" {
		eol = lineEnding(&hujson.Value{Value: obj})
	}
	switch {
	case len(obj.Members) > 0:
		lead := string(obj.Members[0].Name.BeforeExtra)
		if isLineComment && !startsWithLineFeed(lead) {
			// A line comment runs to the end of its line: the member that comes next must start on
			// the following one, or the comment would swallow it. (It continues on the removed
			// member's line when that one did not start a line of its own.)
			lead = eol + lead
		}
		obj.Members[0].Name.BeforeExtra = hujson.Extra(header + lead)
		return
	case !hasComment(tail):
		// Nothing is left in front of the closing brace. What the object's tail holds from its
		// first line break on is the brace's: an indented closing brace keeps the line it was on.
		// (What stands in front of that line break was the removed member's line.) An unindented
		// brace is written behind the comment on its line: behind a line break that ends a line
		// comment, behind one space behind a block comment, as in `{ /* file note */ }`.
		if i := indexLineBreak(tail); i >= 0 {
			behind := tail[i:]
			if strings.Trim(behind, "\r\n") != "" {
				if !isLineComment || startsWithLineFeed(behind) {
					tail = behind
					break
				}
				// A line comment runs to the next "\n", so a lone "\r" that ended its line would
				// leave the brace inside the comment. The brace keeps its line behind a break that
				// ends the comment, and the indentation behind the "\r" comes along.
				line := eol
				if !startsWithLineFeed(line) {
					line = "\n"
				}
				tail = line + behind[lineBreakLen(behind):]
				break
			}
		}
		if isLineComment {
			tail = eol
		} else {
			tail = " "
		}
	case isLineComment && !startsWithLineFeed(tail):
		// Comments remain in front of the closing brace but none starts a new line.
		tail = eol + tail
	}
	// Nothing separates the brace line's own block comment from one that remains in the tail: such
	// a comment always starts its line (one written behind the removed member, on its line, went
	// with the member), so the two never stand back to back.
	obj.AfterExtra = hujson.Extra(header + tail)
}

// takeBraceLineComment hands back the comment an object that has no members keeps on the line of
// its opening brace (`{ /* file note */ }`). With no member to describe, it belongs to the object,
// so the caller writes it in front of the first member it appends, on the brace line, where later
// edits leave it alone.
//
// Left where the parser keeps it, the comment would be printed behind that member, on its line:
// the next append would hand it to the member as its end-of-line comment, and removing the member
// would take it along. The object's tail is left starting on a new line.
func takeBraceLineComment(obj *hujson.Object, eol string) string {
	if len(obj.Members) > 0 {
		return ""
	}
	after := string(obj.AfterExtra)
	head := endOfLinePrefix(after)
	if !hasComment(head) {
		return ""
	}
	rest := after[len(head):]
	if rest != "" {
		rest = eol + rest
	}
	obj.AfterExtra = hujson.Extra(rest)
	return trimBehindComment(head)
}

// trimBehindComment removes the line break that ends head, and the whitespace in front of the
// break when it follows a block comment (the one space of `{ /* file note */ }` is written
// again where the comment is put back). Behind a line comment the whitespace is the user's, and
// goes with the comment: `{ // note \n}` keeps its space.
func trimBehindComment(head string) string {
	if endsWithLineComment(strings.TrimRight(head, " \t\r\n")) {
		return strings.TrimRight(head, "\r\n")
	}
	return strings.TrimRight(head, " \t\r\n")
}

// braceLineComment reports what before carries on the line of the opening brace when that is
// only comments: `{ /* file note */ }`, `{ // note\n}`, `{ /* a */ /* b */ }`. It is the same
// text takeBraceLineComment takes when the first member is appended, so both agree on where the
// object's note ends and a member's own leading comments begin (which is always the next line).
//
// A comment written right behind '{' introduces the object, not the member that happens to be
// first: it is detached before that member is removed and attached to whichever member or brace
// comes next. ok is false when the line holds no comment, or holds anything but comments and
// whitespace. The line break that ends a line comment is not part of it.
func braceLineComment(before string) (comment string, isLineComment bool, ok bool) {
	head := trimBehindComment(endOfLinePrefix(before))
	if !hasComment(head) || !onlyCommentsAndSpace(head) {
		return "", false, false
	}
	return head, endsWithLineComment(head), true
}

// onlyCommentsAndSpace reports whether s is made of whitespace and well-formed comments only.
// The parser never puts anything else on a line in front of a member's name, so this only guards
// against a document that is not what these helpers expect.
func onlyCommentsAndSpace(s string) bool {
	for len(s) > 0 {
		switch {
		case s[0] == ' ' || s[0] == '\t' || s[0] == '\r' || s[0] == '\n':
			s = s[1:]
		case strings.HasPrefix(s, "//"):
			return true // a line comment runs to the end of the line
		case strings.HasPrefix(s, "/*"):
			j := strings.Index(s[2:], "*/")
			if j < 0 {
				return false
			}
			s = s[2+j+2:]
		default:
			return false
		}
	}
	return true
}

// endsWithLineComment reports whether the last comment of s is a line comment. s is comment text
// from one line. A line comment swallows whatever follows it on that line, so it can only be the
// last one.
func endsWithLineComment(s string) bool {
	for {
		i := strings.Index(s, "//")
		j := strings.Index(s, "/*")
		switch {
		case i < 0:
			return false
		case j < 0 || i < j:
			return true
		}
		k := strings.Index(s[j+2:], "*/")
		if k < 0 {
			return false
		}
		s = s[j+2+k+2:]
	}
}

// escapeJSONPointerToken encodes key per RFC 6901 (~ then /).
func escapeJSONPointerToken(token string) string {
	token = strings.ReplaceAll(token, "~", "~0")
	return strings.ReplaceAll(token, "/", "~1")
}

// StandardizeToJSON converts a JSONC document to strict JSON (comments stripped) for parsing.
// A leading UTF-8 BOM is removed and not written back: the result is meant for encoding/json.
// The input buffer is never mutated: hujson aliases the bytes it parses and Standardize rewrites
// comments in place, so the caller's document (which it may still need verbatim) is copied first.
func StandardizeToJSON(raw []byte) ([]byte, error) {
	src, _ := stripBOM(bytes.Clone(raw))
	v, err := Parse(src)
	if err != nil {
		return nil, err
	}
	v.Standardize()
	return v.Pack(), nil
}

// lastMember returns the index of the LAST member of obj named key, or -1 when there is none.
// A JSON decoder keeps the last of duplicate names, so that member is the one in effect and the
// one every editor here must act on. firstMember is the one hujson.Patch removes.
func lastMember(obj *hujson.Object, key string) int {
	idx := -1
	for i := range obj.Members {
		if lit, ok := obj.Members[i].Name.Value.(hujson.Literal); ok && lit.String() == key {
			idx = i
		}
	}
	return idx
}

// firstMember returns the index of the FIRST member of obj named key, or -1 when there is none.
func firstMember(obj *hujson.Object, key string) int {
	return firstMemberWhere(obj, key, nil)
}

// firstMemberWhere returns the index of the first member of obj that is named key and whose value
// makes drop report true (drop nil lets every member go), or -1 when there is none.
func firstMemberWhere(obj *hujson.Object, key string, drop func(*hujson.Value) bool) int {
	for i := range obj.Members {
		if lit, ok := obj.Members[i].Name.Value.(hujson.Literal); !ok || lit.String() != key {
			continue
		}
		if drop == nil || drop(&obj.Members[i].Value) {
			return i
		}
	}
	return -1
}

// firstObjectMember returns the index of the first member of obj named key whose value is an
// object, or -1 when there is none.
func firstObjectMember(obj *hujson.Object, key string) int {
	for i := range obj.Members {
		if lit, ok := obj.Members[i].Name.Value.(hujson.Literal); ok && lit.String() == key {
			if _, isObject := obj.Members[i].Value.Value.(*hujson.Object); isObject {
				return i
			}
		}
	}
	return -1
}

// StripBOM removes a leading UTF-8 BOM from raw and reports whether one was there. It is exported
// for callers that parse a settings document with hujson themselves (such as a reader of the
// byte-exact wire backup, which preserves the BOM the settings file carried) so they accept the
// same documents the editors here accept.
func StripBOM(raw []byte) ([]byte, bool) {
	return stripBOM(raw)
}

// Parse parses a JSONC document the way every editor here does: with hujson, and with what
// JSONC readers accept and hujson alone rejects. That is a document that ends inside a line
// comment, with no line break behind it (`{"a": 1 // note`): the hosts read such a file, hujson
// answers "parsing comment: unexpected EOF". The line break is added before parsing, in the
// document's own spelling, which is the one the editors write at the end anyway
// (ensureFinalNewline). A document that ends inside an unfinished block comment or string is
// not valid JSONC either and stays an error.
//
// The returned value aliases raw, as hujson.Parse's does, except for that one document, where
// it aliases a copy that ends in the added line break.
func Parse(raw []byte) (hujson.Value, error) {
	doc, err := hujson.Parse(raw)
	if err == nil || !endsWithOpenLineComment(raw) {
		return doc, err
	}
	src := make([]byte, 0, len(raw)+2)
	src = append(src, raw...)
	src = append(src, documentLineBreak(src)...)
	retried, rErr := hujson.Parse(src)
	if rErr != nil {
		return doc, err
	}
	return retried, nil
}

// endsWithOpenLineComment reports whether b ends inside a line comment: one that starts outside
// of every string and block comment and is ended by the end of the document rather than by a
// line break. The scan only runs on a document hujson has already rejected, so nothing depends
// on it for a document that is well formed.
func endsWithOpenLineComment(b []byte) bool {
	for i := 0; i < len(b); {
		switch c := b[i]; {
		case c == '"':
			// A string: its content is not comment text, whatever it holds.
			for i++; i < len(b); i++ {
				if b[i] == '\\' {
					i++
				} else if b[i] == '"' {
					i++
					break
				}
			}
		case c == '/' && i+1 < len(b) && b[i+1] == '/':
			// A line comment ends at the next line break, or at the end of the document.
			if j := bytes.IndexByte(b[i:], '\n'); j >= 0 {
				i += j + 1
				continue
			}
			return true
		case c == '/' && i+1 < len(b) && b[i+1] == '*':
			j := bytes.Index(b[i+2:], []byte("*/"))
			if j < 0 {
				return false
			}
			i += 2 + j + 2
		default:
			i++
		}
	}
	return false
}

// stripBOM removes a leading UTF-8 BOM from raw and reports whether one was there.
func stripBOM(raw []byte) ([]byte, bool) {
	if bytes.HasPrefix(raw, utf8BOM) {
		return raw[len(utf8BOM):], true
	}
	return raw, false
}

// withBOM puts back a BOM that stripBOM removed, so a file the host wrote with one keeps it.
func withBOM(out []byte, bom bool) []byte {
	if !bom {
		return out
	}
	return append(bytes.Clone(utf8BOM), out...)
}

// ensureFinalNewline terminates a packed document with its own line ending.
func ensureFinalNewline(out, eol string) string {
	if endsWithLineBreak(out) {
		return out
	}
	return out + eol
}

// lineEnding reports the line ending doc is written with: "\r\n" when any of its whitespace or
// comments contains one; "\r" when its line breaks are all lone "\r" and it has one; else "\n".
// Text inserted into the document uses the same ending, so an edit never mixes "\n" into a "\r\n"
// file, nor "\n" into one written with "\r" alone.
func lineEnding(doc *hujson.Value) string {
	switch {
	case hasCRLF(doc):
		return "\r\n"
	case !hasLineBreakByte(doc, '\n') && hasLineBreakByte(doc, '\r'):
		return "\r"
	default:
		return "\n"
	}
}

var crlf = []byte("\r\n")

func hasCRLF(v *hujson.Value) bool {
	if bytes.Contains(v.BeforeExtra, crlf) || bytes.Contains(v.AfterExtra, crlf) {
		return true
	}
	switch c := v.Value.(type) {
	case *hujson.Object:
		if bytes.Contains(c.AfterExtra, crlf) {
			return true
		}
		for i := range c.Members {
			if hasCRLF(&c.Members[i].Name) || hasCRLF(&c.Members[i].Value) {
				return true
			}
		}
	case *hujson.Array:
		if bytes.Contains(c.AfterExtra, crlf) {
			return true
		}
		for i := range c.Elements {
			if hasCRLF(&c.Elements[i]) {
				return true
			}
		}
	}
	return false
}

// hasLineBreakByte reports whether any whitespace or comment of v contains the line break byte c.
func hasLineBreakByte(v *hujson.Value, c byte) bool {
	if bytes.IndexByte(v.BeforeExtra, c) >= 0 || bytes.IndexByte(v.AfterExtra, c) >= 0 {
		return true
	}
	switch o := v.Value.(type) {
	case *hujson.Object:
		if bytes.IndexByte(o.AfterExtra, c) >= 0 {
			return true
		}
		for i := range o.Members {
			if hasLineBreakByte(&o.Members[i].Name, c) || hasLineBreakByte(&o.Members[i].Value, c) {
				return true
			}
		}
	case *hujson.Array:
		if bytes.IndexByte(o.AfterExtra, c) >= 0 {
			return true
		}
		for i := range o.Elements {
			if hasLineBreakByte(&o.Elements[i], c) {
				return true
			}
		}
	}
	return false
}

// useLineEnding rewrites the line breaks of a value to eol, the line ending of the document it goes
// into. encoding/json always emits "\n", which would otherwise be mixed into a "\r\n" document; and
// a value packed from a "\r\n" backup carries "\r\n", which would be mixed into a "\n" document
// when the file was rewritten with another line ending while it was wired. The document wins in
// both directions. Extras that carry no line break are left untouched (a non-nil empty AfterExtra
// marks a trailing comma).
func useLineEnding(v *hujson.Value, eol string) {
	v.BeforeExtra = replaceLineBreaks(v.BeforeExtra, eol)
	v.AfterExtra = replaceLineBreaks(v.AfterExtra, eol)
	switch c := v.Value.(type) {
	case *hujson.Object:
		c.AfterExtra = replaceLineBreaks(c.AfterExtra, eol)
		for i := range c.Members {
			useLineEnding(&c.Members[i].Name, eol)
			useLineEnding(&c.Members[i].Value, eol)
		}
	case *hujson.Array:
		c.AfterExtra = replaceLineBreaks(c.AfterExtra, eol)
		for i := range c.Elements {
			useLineEnding(&c.Elements[i], eol)
		}
	}
}

// replaceLineBreaks rewrites every line break in b to eol. It is idempotent: a "\r\n" that is
// already there (a value packed from a "\r\n" document) is not doubled into "\r\r\n", so a value
// may pass through useLineEnding more than once, as a statusLine does on every re-transplant. A
// lone "\r" is a line break too, and becomes eol like the others.
func replaceLineBreaks(b []byte, eol string) []byte {
	if b == nil || (!bytes.Contains(b, []byte("\n")) && !bytes.Contains(b, []byte("\r"))) {
		return b
	}
	if bytes.Contains(b, []byte("\r")) {
		b = bytes.ReplaceAll(b, []byte("\r\n"), []byte("\n"))
		b = bytes.ReplaceAll(b, []byte("\r"), []byte("\n"))
	}
	if eol == "\n" {
		return b
	}
	return bytes.ReplaceAll(b, []byte("\n"), []byte(eol))
}

// hasComment reports whether extra (whitespace and comments only) contains a comment.
func hasComment(extra string) bool {
	return strings.Contains(extra, "//") || strings.Contains(extra, "/*")
}

// endOfLinePrefix returns the part of extra that sits on the same line as the value before it:
// everything up to and including the first line break that is outside a block comment. A block
// comment that opens on that line and closes on a later one is taken whole, so it is never cut
// in two (a comma emitted inside it would swallow the rest of the document). A lone "\r" ends the
// line as "\n" and "\r\n" do (lineBreakLen), with one exception: a line comment runs to the next
// "\n", whatever stands between, because that is how the parsers read it (hujson ends a line
// comment at "\n" alone). Cutting the line at a "\r" inside a line comment would write a comma
// into the comment, or leave the rest of the document commented out.
func endOfLinePrefix(extra string) string {
	for i := 0; i < len(extra); {
		if n := lineBreakLen(extra[i:]); n > 0 {
			return extra[:i+n]
		}
		switch {
		case extra[i] == ' ' || extra[i] == '\t':
			i++
		case strings.HasPrefix(extra[i:], "//"):
			if j := strings.IndexByte(extra[i:], '\n'); j >= 0 {
				return extra[:i+j+1]
			}
			return extra
		case strings.HasPrefix(extra[i:], "/*"):
			if j := strings.Index(extra[i+2:], "*/"); j >= 0 {
				i += 2 + j + 2
				continue
			}
			return extra
		default:
			// Not whitespace or a comment; never produced by the parser. Leave the rest alone.
			return extra[:i]
		}
	}
	return extra
}

// peelEndOfLineComment moves an end-of-line comment that hujson parked in obj.AfterExtra back
// onto the last member, the one it annotates. The parser hands the last value's AfterExtra to
// Object.AfterExtra when it reaches the closing brace, so for `{"a": true // keep\n}` the comment
// lives there and would be emitted after any member appended later. Only what shares the value's
// line moves; comments on their own lines in front of the closing brace stay put, behind the line
// break that separated them (foldEndOfLineComment tells them apart by it). The comment keeps its
// line break because Pack writes the comma after AfterExtra.
//
// The line break that ended the commented line is written in front of whatever follows it in the
// tail, so the blank line of `"a": 1 // keep\n\n}` survives a wire -> unwire round trip: left
// out, that blank line doubled as the line break in front of the closing brace and was lost.
//
// Whatever the last member already keeps in its own AfterExtra is never dropped. With a trailing
// comma that is where a comment written in front of the comma lives (`"a": 1 /* c */, // keep`):
// the comma itself then moves behind the comment, since Pack writes exactly one separator there.
func peelEndOfLineComment(obj *hujson.Object) {
	if len(obj.Members) == 0 {
		return
	}
	after := string(obj.AfterExtra)
	head := endOfLinePrefix(after)
	if !hasComment(head) {
		return
	}
	last := &obj.Members[len(obj.Members)-1].Value
	own := string(last.AfterExtra)
	if own != "" && !strings.HasPrefix(head, " ") && !strings.HasPrefix(head, "\t") {
		own += " "
	}
	last.AfterExtra = hujson.Extra(own + head)
	rest := after[len(head):]
	if rest == "" {
		// Nothing is written behind the commented line but the closing brace. When the document
		// spells that line break as a lone "\r", it is also the line break the brace starts on:
		// it stays in the tail, or the caller would write a "\n" for the empty tail and the
		// round trip would not hand the document back as it was. (A "\n" there is what the
		// caller writes anyway.)
		if trailingLineBreak(head) == "\r" {
			obj.AfterExtra = hujson.Extra("\r")
			return
		}
		obj.AfterExtra = nil
		return
	}
	// The line break that ended the commented line, in the document's own spelling. It belongs
	// to the tail, not to the member: foldEndOfLineComment writes it back in front of the tail.
	obj.AfterExtra = hujson.Extra(trailingLineBreak(head) + rest)
}

// foldEndOfLineComment reverses peelEndOfLineComment once the member that followed the comment
// has been removed and the commented member is the last one again. The parser would have kept such
// a comment in Object.AfterExtra; restoring that shape drops the comma the peel made necessary, so
// wire followed by unwire hands back the user's document byte for byte. removeMembers puts the
// comma of a document written with trailing commas back afterwards.
//
// Only a closing that starts on its own line takes the comment back: whitespace, or comments that
// were written in front of the closing brace. A comment on the removed member's own line (and an
// inline block comment, which does not end the line) leaves the comma where the parser put it.
//
// What the member kept in front of the comment stays with it: the peel appended the comment to
// the member's own AfterExtra, so the comment is its last line and everything on the lines before
// is the member's. A comma written on a line of its own (`"a": 1 // c\n, // keep\n}`) is such a
// case, and so is a blank line in front of the comma.
func foldEndOfLineComment(obj *hujson.Object) {
	if len(obj.Members) == 0 {
		return
	}
	last := &obj.Members[len(obj.Members)-1].Value
	after := string(last.AfterExtra)
	if last.AfterExtra == nil || !endsWithLineBreak(after) {
		return
	}
	closing := string(obj.AfterExtra)
	if !startsWithLineBreak(closing) {
		return
	}
	// The comment the peel moved is everything from the first line on that holds no line break
	// outside a block comment: the same measure endOfLinePrefix took of the object's tail.
	own := 0
	for {
		nl := indexLineBreak(after[own:])
		if nl < 0 || own+nl+lineBreakLen(after[own+nl:]) == len(after) {
			break // the last line break: nothing behind it starts a line
		}
		if endOfLinePrefix(after[own:]) == after[own:] {
			break
		}
		own += nl + lineBreakLen(after[own+nl:])
	}
	if !hasComment(after[own:]) {
		// The last line holds no comment, so none was moved onto this member: what it keeps behind
		// its value (a blank line in front of the trailing comma) is the document's own and stays.
		return
	}
	obj.AfterExtra = hujson.Extra(strings.TrimRight(after[own:], "\r\n") + closing)
	last.AfterExtra = nil
	if own > 0 {
		last.AfterExtra = hujson.Extra(after[:own])
	}
}

// ensureClosingNewline keeps what hujson stores in front of the closing brace (comments, blank
// lines) and only guarantees the line break a following member needs before '}'. closing is what
// is written in front of the brace when nothing is: the document's line ending and, for a nested
// object, the indentation of its closing line. Whatever is left there without a line break is
// whitespace: a comment on the line of the brace, or of the last member, has already been handed
// to the member it belongs to (takeBraceLineComment, peelEndOfLineComment).
func ensureClosingNewline(obj *hujson.Object, closing string) {
	if indexLineBreak(string(obj.AfterExtra)) < 0 {
		obj.AfterExtra = hujson.Extra(closing)
	}
}

// dedent removes the leading whitespace that every non-blank line of s has in common, so the
// lines keep their indentation relative to one another and nothing else. A blank line takes no
// part in finding that whitespace, and loses it like every other line when it carries it (a
// blank line that is less indented stays as it is).
func dedent(s string) string {
	lines := strings.Split(s, "\n")
	common, seen := "", false
	for _, l := range lines {
		indent := l[:len(l)-len(strings.TrimLeft(l, " \t"))]
		if indent == l {
			continue // a blank line
		}
		if !seen {
			common, seen = indent, true
			continue
		}
		j := 0
		for j < len(common) && j < len(indent) && common[j] == indent[j] {
			j++
		}
		common = common[:j]
	}
	if common == "" {
		return s
	}
	for i, l := range lines {
		if strings.HasPrefix(l, common) {
			lines[i] = l[len(common):]
		}
	}
	return strings.Join(lines, "\n")
}

// leadBlock writes the comment lines of lead (as normaliseLead returns them: one comment per
// line, each line ended by eol, no indentation) in front of a member: every line indented the
// two spaces the member has, with the member itself on the line that follows.
func leadBlock(lead, eol string) string {
	lines := strings.Split(strings.TrimSuffix(lead, eol), eol)
	for i := range lines {
		lines[i] = "  " + lines[i]
	}
	return strings.Join(lines, eol) + eol + "  "
}

// normaliseLead turns the leading comments carried over with a value into either "" (the member
// carries no comment: whitespace-only input is the layout of its source document, not a comment,
// and so is a comment on the line in front of the member's own first line) or a block of comment
// lines in the document's line ending, stripped of that surrounding layout. It is what an
// appended member is given; a member that is only swapped keeps the lead it has.
func normaliseLead(lead string, eol string) string {
	if strings.TrimSpace(lead) == "" {
		return ""
	}
	// What is written on the line in front of the member's own first line is not the member's to
	// carry: for a first member it is the object's note on the opening brace (the text
	// braceLineComment tells apart), for a later one it sits behind the previous member's comma.
	// The current document keeps its own, whatever the user has made of it since; only comments on
	// lines of their own in front of the member travel. A lead without any line break is all on
	// that one line, so a comment in it is never carried, be it one block comment or two, or one
	// that runs over several lines.
	if head := endOfLinePrefix(lead); hasComment(head) {
		lead = lead[len(head):]
		if strings.TrimSpace(lead) == "" {
			return ""
		}
	}
	lead = toLineFeeds(lead)
	lead = strings.TrimRight(lead, " \t\n")
	// The caller re-creates the member's indentation; drop the line break that preceded the comment
	// in its source and the indentation every line of it has in common, so no blank line or
	// over-indentation is injected and a lead of several lines comes out straight.
	lead = strings.TrimPrefix(lead, "\n")
	lead = dedent(lead)
	if !strings.HasSuffix(lead, "\n") {
		lead += "\n"
	}
	if eol != "\n" {
		lead = strings.ReplaceAll(lead, "\n", eol)
	}
	return lead
}

// A line break, to the editors here, is what a JSON reader takes for one: "\r\n", a lone "\n", and
// a lone "\r" (which very old Mac editors wrote, and which a file patched by hand can hold).
// hujson's lexer skips all three as whitespace, but counts "\n" alone when it decides which
// comments travel with the member it removes, so the editors measure the lines of a document
// themselves (lineBreakLen) rather than trusting that count.

// lineBreakLen reports how many bytes the line break at the start of s takes, 0 when s does not
// start with one: 2 for "\r\n", 1 for a lone "\n" or a lone "\r".
func lineBreakLen(s string) int {
	switch {
	case strings.HasPrefix(s, "\r\n"):
		return 2
	case s != "" && (s[0] == '\n' || s[0] == '\r'):
		return 1
	default:
		return 0
	}
}

// indexLineBreak returns the byte offset where the first line break of s starts, or -1. A "\r\n"
// starts at its '\r', so s[i:] begins with the whole line break (lineBreakLen says how long).
func indexLineBreak(s string) int {
	for i := 0; i < len(s); i++ {
		if s[i] == '\r' || s[i] == '\n' {
			return i
		}
	}
	return -1
}

// lastIndexLineBreak returns the byte offset where the last line break of s starts, or -1. A "\r\n"
// starts at its '\r'.
func lastIndexLineBreak(s string) int {
	i := strings.LastIndexAny(s, "\r\n")
	if i < 0 {
		return -1
	}
	if s[i] == '\n' && i > 0 && s[i-1] == '\r' {
		i--
	}
	return i
}

// startsWithLineBreak reports whether s begins with a line break.
func startsWithLineBreak(s string) bool {
	return lineBreakLen(s) > 0
}

// endsWithLineBreak reports whether s ends with a line break.
func endsWithLineBreak(s string) bool {
	return strings.HasSuffix(s, "\n") || strings.HasSuffix(s, "\r")
}

// trailingLineBreak returns the line break s ends with, "" when it ends with none: "\r\n" as one,
// a lone "\r" or a lone "\n" as itself.
func trailingLineBreak(s string) string {
	if strings.HasSuffix(s, "\r\n") {
		return "\r\n"
	}
	if endsWithLineBreak(s) {
		return s[len(s)-1:]
	}
	return ""
}

// leadingLineBreak returns the line break s starts with, "" when it starts with none.
func leadingLineBreak(s string) string {
	return s[:lineBreakLen(s)]
}

// toLineFeeds rewrites every line break of s as a lone "\n", so that a text measured in lines can
// be split and joined on "\n" whatever line ending it was written with.
func toLineFeeds(s string) string {
	if !strings.Contains(s, "\r") {
		return s
	}
	s = strings.ReplaceAll(s, "\r\n", "\n")
	return strings.ReplaceAll(s, "\r", "\n")
}

// startsWithLineFeed reports whether s begins with "\n" or "\r\n": the line break that ends a
// line comment. A lone "\r" does not, since the parsers read the comment on past it.
func startsWithLineFeed(s string) bool {
	return strings.HasPrefix(s, "\n") || strings.HasPrefix(s, "\r\n")
}

// documentLineBreak returns the line break given to a document that ends inside a line comment:
// "\r\n" when the document is written with CRLF, "\n" otherwise. A document whose line breaks
// are all lone "\r" gets "\n" too: a line comment ends at "\n", and nothing else ends it.
func documentLineBreak(src []byte) string {
	if bytes.Contains(src, crlf) && !hasLoneLineFeed(src) {
		return "\r\n"
	}
	return "\n"
}

// hasLoneLineFeed reports whether b holds a "\n" that no "\r" is written in front of.
func hasLoneLineFeed(b []byte) bool {
	for i, c := range b {
		if c == '\n' && (i == 0 || b[i-1] != '\r') {
			return true
		}
	}
	return false
}
