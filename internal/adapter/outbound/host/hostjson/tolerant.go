// Package hostjson decodes status-line JSON payloads sent by agent hosts on stdin.
//
// A host's payload is untrusted, version-drifting input: a new host release may start sending a
// float where an int used to be, or a number that overflows the Go type the payload struct uses.
// With a plain json.Unmarshal any single such field fails the WHOLE decode and the status line
// goes blank. Unmarshal keeps the contract strict for malformed JSON (so tests catch real
// contract breaks) but degrades gracefully for unrepresentable numbers: it retries with every
// numeric leaf the target cannot represent either repaired (50000.0 in an int field) or replaced
// by null (1e400 in a float64 field), so the rest of the payload still renders.
//
// The repair is bounded in two ways, so that a payload cannot hold the status line hostage: at
// most maxPasses leaves are ever changed, and at most maxRepairWork is read while they are found.
// A document that is still rejected after that is reported like one that was never repairable.
package hostjson

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
)

// maxPasses bounds the number of leaves a single call changes. Every pass replaces one offending
// leaf with a value the decoder accepts, so a document is repaired after its last bad leaf; the
// bound only stops a decoder that keeps rejecting a document we no longer know how to change.
const maxPasses = 64

// maxRepairWork bounds the work of the repair, in bytes read. Every pass is charged what it really
// reads. The engine always stops at the FIRST offending leaf and has no resume position: after a
// repair it decodes the document again from byte 0, so each engine pass is charged what it read
// before it stopped (up to the whole document), and the engine passes over a document with N bad
// leaves cost N partial reads, not one. A walk is charged two bytes per byte, a plain decode three
// (it reads on after an error and is the slowest read). Copying bytes for a splice is not charged:
// it is a copy, not a read.
//
// The bound is what a document may cost at most: at most maxPasses engine passes, each reading up
// to the whole document, and one plain decode. Over a document of up to 4 MiB (the status line's
// cap on a host's payload) that is 64 x 4 MiB + 3 x 4 MiB, about 268 MiB, well inside this bound,
// so the budget never cuts a payload that passes the stdin cap on the engine path: only the pass
// bound stops it. It is the walk path that can reach the budget, with a document of a few megabytes
// whose repair needs dozens of walk passes (each a walk, a plain decode and two engine stops), and
// such a document is then reported with the decoder's error instead of being read on.
//
// It is a variable for the tests alone, which lower it to see the bound act; nothing else writes it.
var maxRepairWork int64 = 1 << 30

// Unmarshal decodes raw into v like json.Unmarshal. If that fails because a numeric value cannot
// be represented by the destination type (overflow, or a float where an int is expected), it
// repairs or neutralizes the offending leaf and retries, until the document decodes or nothing
// more can be done. A whole-number literal that fits an integer field is kept (50000.0 and 5e4
// both decode to 50000); anything else becomes null.
//
// Strictness is unchanged for everything else: syntax errors, and a JSON value of the wrong
// KIND for its destination (a number where a string, bool, struct or slice is expected), are
// returned exactly as json.Unmarshal reported them. Only representability failures of numeric
// leaves are tolerated. When something cannot be repaired, the error names the problem that is
// still unsolved, never one that an earlier pass already repaired.
//
// Only the bytes of offending numeric leaves differ between raw and the document that is finally
// decoded: formatting, member order and repeated members are kept, so the member that wins is
// the one a plain decode would pick. A numeric leaf behind a type with its own UnmarshalJSON or
// UnmarshalText is repaired as well when that method returns the decoder's error for it.
//
// v is written by at most two decodes: the first attempt, exactly as json.Unmarshal decodes it,
// and, when a repair succeeds, once more with the corrected document into a destination that
// holds nothing, so a destination that is not idempotent under a repeated decode (a map keyed by
// NaN, an UnmarshalJSON that appends) does not accumulate what the attempt in between left there.
// What v held before the call is therefore not merged into the result when a repair was needed:
// the result is what json.Unmarshal puts into a new value of v's type. When Unmarshal returns an
// error, v is as json.Unmarshal leaves it.
func Unmarshal(raw []byte, v any) error {
	rv := reflect.ValueOf(v)
	settable := rv.IsValid() && rv.Kind() == reflect.Pointer && !rv.IsNil() && rv.Elem().CanSet()
	// reset empties the destination for the final decode, as far as it can.
	reset := func() {
		if settable {
			rv.Elem().SetZero()
		}
	}

	err := json.Unmarshal(raw, v)
	if err == nil {
		return nil
	}
	if _, ok := classifyTypeError(err); !ok {
		return err // v is as json.Unmarshal leaves it
	}

	r := newRepairer(rv.Type().Elem())
	// When the engine's own passes were enough, the decode that finds that out is also the one
	// that writes v, so no further decode is needed. That is only known after the decode: one
	// that fails leaves v as the plain decoder leaves it, and the repair goes on in fresh values.
	wrote := false
	r.decide = func(cur []byte) error {
		err := json.Unmarshal(cur, r.empty())
		if err != nil || !settable {
			return err
		}
		reset()
		if err := json.Unmarshal(cur, v); err != nil {
			return err
		}
		wrote = true
		return nil
	}
	cur := r.correct(raw)
	if r.unsolved == nil {
		if wrote {
			return nil
		}
		reset()
		return json.Unmarshal(cur, v)
	}
	// v was not written by the repair (a decode that writes v returns nil, and nil settles
	// the repair), so it still holds what the first attempt left in it, as json.Unmarshal
	// leaves it: the contract for a failed call.
	return r.unsolved
}

// typeProblem describes one json.UnmarshalTypeError about a JSON number that its destination
// cannot represent.
type typeProblem struct {
	ute *json.UnmarshalTypeError
	// literal is the offending number exactly as the decoder reports it in
	// UnmarshalTypeError.Value: as it was written for a bare number ("1.5", "1e400", "50000.0"),
	// and as its decoded text for a quoted one (a `,string` field).
	literal string
}

// classifyTypeError converts a decoding error into a typeProblem. ok is false for syntax errors
// and for kind mismatches (number into string/bool/struct/...), which stay fatal.
//
// The two failure classes are told apart by what the standard library puts in the error, an
// approach verified empirically on Go 1.27.4 (see TestUnmarshalNumberIntoNonNumericIsError):
//
//   - numeric leaf, fractional or out of range: Value == "number <literal>"
//     (e.g. "number 1.5", "number 1e400", "number 99999999999999999999999").
//   - number where a non-numeric type is expected: Value == "number" with no literal.
//
// The Go type is checked as well so a bare "number" can never be mistaken for a tolerated leaf.
func classifyTypeError(err error) (typeProblem, bool) {
	var ute *json.UnmarshalTypeError
	if !errors.As(err, &ute) {
		return typeProblem{}, false
	}
	value := strings.TrimSpace(ute.Value)
	literal, hasLiteral := strings.CutPrefix(value, "number")
	if !hasLiteral {
		return typeProblem{}, false // "string", "bool", "object", "array"...
	}
	literal = strings.TrimSpace(literal)
	// Number into string/bool/struct/slice is a real contract break and stays an error. The
	// decoder reports the leaf type that rejected the value, so a pointer or interface type
	// here is not a numeric leaf either.
	t := ute.Type
	if literal == "" || t == nil || !isNumericGoKind(t.Kind()) {
		return typeProblem{}, false
	}
	return typeProblem{ute: ute, literal: literal}, true
}

// isNumericGoKind reports whether a number literal could ever populate a value of kind k.
func isNumericGoKind(k reflect.Kind) bool {
	return isIntegerGoKind(k) || k == reflect.Float32 || k == reflect.Float64
}

// isIntegerGoKind reports whether k is one of the fixed-size integer kinds. time.Duration and
// other named integer types have one of these kinds too.
func isIntegerGoKind(k reflect.Kind) bool {
	switch k {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return true
	}
	return false
}

// repairer looks for a corrected copy of a document of which the plain decoder reported a
// numeric problem. It never decodes into the caller's value: every decode but the last goes into
// a fresh value, so nothing a failed attempt leaves behind adds up (json.Unmarshal reuses an
// existing map and calls UnmarshalJSON on the existing receiver, so decoding the same document
// into one value twice is not the same as decoding it once).
type repairer struct {
	fresh reflect.Value // a value of the destination's type, emptied before every decode
	// decide settles whether a problem is left after the engine's own passes. Unmarshal supplies
	// the decode that writes the caller's value, so that no extra decode is needed when they were
	// enough; nil stands for a plain decode into fresh.
	decide   func(cur []byte) error
	edits    int
	passes   int // engine passes of the engine loop: one per bad leaf, plus the clean pass (see correct)
	work     int64
	rejected []int64 // leaves a walk tried in vain, by end offset
	unsolved error
}

func newRepairer(t reflect.Type) *repairer {
	return &repairer{fresh: reflect.New(t)}
}

// correct returns raw with as many offending leaves repaired as maxPasses and maxRepairWork
// allow. When a problem remains, unsolved holds the plain decoder's error for the document as it
// then stands and the returned bytes must not be used.
func (r *repairer) correct(raw []byte) []byte {
	cur := raw
	// The engine drives: it stops at the first leaf it cannot represent and says exactly where
	// that leaf is, so one pass costs one partial decode and a splice. It has no resume position:
	// the next pass decodes from byte 0 again, so every pass is charged what it read on its own,
	// and N bad leaves cost N reads of the document up to the Nth leaf (see maxRepairWork). The
	// pass after the last splice finds the document clean and reads all of it; at the pass bound
	// the loop stops before that pass.
	for r.edits < maxPasses && r.work < maxRepairWork {
		serr, _ := engineError(cur, r.empty())
		r.passes++
		// What this pass read: everything up to the offending leaf, or the whole document when it
		// decodes or the engine stops on something that is not a numeric leaf.
		at := int64(len(cur))
		if serr != nil {
			at = serr.ByteOffset
		}
		r.work += at
		problem, ok := engineProblem(cur, serr)
		if !ok {
			// The engine stopped on something that is not a numeric leaf, or decodes the document:
			// the plain decoder takes over from here.
			break
		}
		fixed, ok := spliceLeaf(cur, serr, problem)
		if !ok {
			break
		}
		cur, r.edits = fixed, r.edits+1
	}

	// One plain decode says whether a problem is left, and which.
	err := r.settle(cur)
	problem, ok := classifyTypeError(err)
	// What is left is located by the plain decoder's own error, on the document's bytes.
	for ok && r.edits < maxPasses && r.work < maxRepairWork {
		fixed, next := r.locate(cur, problem)
		if fixed == nil {
			break
		}
		cur, r.edits, err = fixed, r.edits+1, next
		problem, ok = classifyTypeError(err)
	}
	if err != nil {
		r.unsolved = err
	}
	return cur
}

// settle decodes cur once to find out whether a problem is left, and returns the decoder's error.
func (r *repairer) settle(cur []byte) error {
	if r.decide != nil {
		decide := r.decide
		r.decide = nil
		return decide(cur)
	}
	return r.plain(cur)
}

// plain decodes cur into a fresh value and returns the plain decoder's error for it.
func (r *repairer) plain(cur []byte) error {
	r.work += 3 * int64(len(cur))
	return json.Unmarshal(cur, r.empty())
}

// empty empties the reusable destination and returns it ready for a decode.
func (r *repairer) empty() any {
	r.fresh.Elem().SetZero()
	return r.fresh.Interface()
}

// engineError decodes cur into a fresh value the way the plain decoder does, but with the engine
// reporting: the decode stops at the first problem. It returns that problem with its position,
// or a nil serr when the document decodes or the problem is not a semantic one. What the engine
// read is charged in full, exactly as the engine loop charges its own passes.
func (r *repairer) engineError(cur []byte) (*jsonv2.SemanticError, error) {
	serr, err := engineError(cur, r.empty())
	if serr != nil {
		r.work += serr.ByteOffset // what the engine read before it stopped
	} else {
		r.work += int64(len(cur))
	}
	return serr, err
}

// engineError decodes cur into v with the options of the v1 decoder but v2 error reporting.
//
// Why a second decoder is needed (established by probes on Go 1.27.4, the toolchain in go.mod):
// encoding/json is implemented on top of encoding/json/v2, and the v1 UnmarshalTypeError is
// synthesized from a *jsonv2.SemanticError by flattening its JSON Pointer into
// UnmarshalTypeError.Field, joining the tokens with '.'. That spelling is ambiguous: in
// "dotted.a.b" the key "a.b" cannot be told from the path dotted -> a -> b, and the path
// "used_percentage" is a textual suffix of "cw.used_percentage". The probe showed the v1 error
// does not expose the pointer (errors.As to *jsonv2.SemanticError is false), while the engine
// that produced it does: the same bytes decoded with ReportErrorsWithLegacySemantics(false)
// return a SemanticError whose JSONPointer is the exact, tokenized path ("/dotted/a.b" is one
// token, "/items/0/used_percentage" three, and a key "a/b" is escaped as "a~1b" so it stays one
// token), whose ByteOffset is the start of the offending token and whose JSONValue is that
// token's bytes. Unlike the v1 decoder the engine stops at the first problem instead of reading
// on and reporting the first one, which is what makes a pass cheap.
func engineError(cur []byte, v any) (*jsonv2.SemanticError, error) {
	err := jsonv2.Unmarshal(cur, v, json.DefaultOptionsV1(), json.ReportErrorsWithLegacySemantics(false))
	var serr *jsonv2.SemanticError
	if errors.As(err, &serr) {
		return serr, err
	}
	return nil, err
}

// engineProblem converts the engine's error for a numeric leaf into the problem the v1 decoder
// reports for it. ok is false when the engine stopped for anything else: a value of the wrong
// kind, an object KEY the destination map cannot take, a member whose own UnmarshalJSON failed,
// or a clean decode (serr == nil).
//
// The engine decodes with the options of the v1 decoder, so it rejects the numeric leaves the
// v1 decoder rejects, and it reports a bad value before anything else it could object to in the
// same object (probed on Go 1.27.4): a name that folds onto another one is reported as "ambiguous
// object member name" only once no value is wrong, and two Go fields with one name are reported
// as a conflict of the struct before anything is read, which the v1 decoder never reports at all.
// So the v1 decoder's own numeric errors do not get past the engine loop, and what reaches the
// walk is an error that a member's own method returned. An error of the decoder's own would
// reach it on a toolchain whose engine let one through; the walk takes that all the same.
func engineProblem(cur []byte, serr *jsonv2.SemanticError) (typeProblem, bool) {
	// A kind mismatch (a number where a string, bool, struct or slice is expected) comes with no
	// wrapped error and no JSONValue, whatever the token: what prints as "null" is the empty value,
	// not the offending bytes. A member whose own method failed comes with that method's error and
	// no JSONValue either. Both are refused here; the Go type and the bytes of the document are
	// checked again further down, so a report that slips past is still not spliced.
	if serr == nil || serr.Err == nil || len(serr.JSONValue) == 0 || !serr.JSONPointer.IsValid() {
		return typeProblem{}, false
	}
	t := serr.GoType
	if t == nil || !isNumericGoKind(t.Kind()) {
		return typeProblem{}, false
	}
	var literal string
	switch serr.JSONKind {
	case jsontext.KindNumber: // a bare number token
		literal = string(serr.JSONValue)
	case jsontext.KindString:
		// A quoted token is the value of a `,string` field (reported by its decoded text) or an
		// object KEY that could not be converted to the map's key type ("lots" or "7.5" in
		// map[int64]int64). The engine reports both alike, so the document settles which one it is.
		if objectKeyAt(cur, serr) {
			return typeProblem{}, false
		}
		// Like the v1 decoder: invalid UTF-8 is replaced, not refused.
		text, _ := jsontext.AppendUnquote(nil, serr.JSONValue)
		literal = string(text)
	default:
		return typeProblem{}, false
	}
	if literal == "" {
		return typeProblem{}, false
	}
	return typeProblem{
		ute: &json.UnmarshalTypeError{
			Value:  "number " + literal,
			Type:   t,
			Field:  joinTokens(tokensOf(serr.JSONPointer)),
			Offset: serr.ByteOffset + int64(len(serr.JSONValue)),
		},
		literal: literal,
	}, true
}

// locate returns cur with the leaf that problem describes changed, and the plain decoder's
// error for the result (nil when it decodes). fixed is nil when no leaf can be found whose
// change makes the decoder's view of the document move: then the problem is not ours to solve.
//
// The plain decoder's error carries the leaf's path as it is written in the document and, for
// an error of the decoder's own, the offset just past the offending token; so the document is
// walked in order and every value that spells that path and holds that literal is tried where
// it lies, and nothing is re-encoded. The error came from a member's own method or from the
// decoder itself; the latter reaches this function only where the engine let it pass (see
// engineProblem). A generic decode cannot do this: it keeps only the last
// of repeated members and its re-encoding sorts them, which turns a leaf that a splice repairs
// into a spurious error, lets a later member overwrite a healthy one and drops a kind mismatch
// that is still in the document.
//
// Every change is checked against the decoder itself: the plain decode of the result must
// report another problem, or none, or the engine must stop elsewhere. That is what tells a
// repeated member from the offender, settles two readings of one flattened path, and finds a
// leaf behind a member whose own UnmarshalJSON reports offsets of its own.
func (r *repairer) locate(cur []byte, problem typeProblem) (fixed []byte, next error) {
	serr, _ := r.engineError(cur)
	if serr != nil && objectKeyAt(cur, serr) {
		// The problem is an object KEY the destination map cannot take. A key cannot become
		// null, the document would stop parsing, and renumbering one is out of scope: not even a
		// walk is tried, and the caller reports the decoder's own clear error.
		return nil, nil
	}
	r.rejected = r.rejected[:0]
	// The error came out of a member's own UnmarshalJSON or UnmarshalText: its path is relative
	// to that member, so the leaf is looked for below it first.
	if base, ok := unmarshalerBase(serr, problem); ok && len(base) > 0 {
		if fixed, next = r.spliceMatching(cur, problem, base); fixed != nil {
			return fixed, next
		}
	}
	return r.spliceMatching(cur, problem, nil)
}

// unmarshalerBase reports the member whose own UnmarshalJSON or UnmarshalText returned problem,
// when the engine's error says so. json.Unmarshal returns such a method's error verbatim, so the
// path in it is relative to the bytes the method was given: for {"c":{"x":1.5}} decoded into a
// struct whose member c has such a method, the error names "x", not "c.x". The engine annotates
// the very same error with the member's position, and its error wraps the method's.
func unmarshalerBase(serr *jsonv2.SemanticError, problem typeProblem) ([]string, bool) {
	if serr == nil || !serr.JSONPointer.IsValid() {
		return nil, false
	}
	var ute *json.UnmarshalTypeError
	if !errors.As(serr.Err, &ute) || ute.Value != problem.ute.Value ||
		ute.Type != problem.ute.Type || ute.Field != problem.ute.Field {
		return nil, false
	}
	return tokensOf(serr.JSONPointer), true
}

// spliceMatching walks cur and changes the first value below base whose path from there spells
// problem.ute.Field and whose text is the offending literal, as far as that moves the decoder's
// view of the document (see repairer.advanced). base nil means paths are spelled from the root.
// Every leaf tried in vain is remembered, so that a later walk does not try it again.
func (r *repairer) spliceMatching(cur []byte, problem typeProblem, base []string) (fixed []byte, next error) {
	r.work += 2 * int64(len(cur))
	// A document the walk cannot read holds nothing to try: the plain decoder's error for it is
	// then what Unmarshal reports.
	_ = walkLeaves(cur, func(leaf leafSpan, path []string, val jsontext.Value) bool {
		if len(path) < len(base) || joinTokens(path[len(base):]) != problem.ute.Field ||
			!leafHolds(leaf, val, problem.literal) || slices.Contains(r.rejected, leaf.end) {
			return false
		}
		trial := splice(cur, leaf.start, leaf.end, leafReplacement(leaf.quoted, problem))
		next = r.plain(trial)
		if r.advanced(cur, trial, leaf.start, leaf.end, problem, next) {
			fixed = trial
			return true
		}
		r.rejected = append(r.rejected, leaf.end)
		return false
	})
	return fixed, next
}

// advanced reports whether changing the leaf cur[start:end] moved the decoder's view of the
// document: the plain decoder no longer reports the same problem at the same place, or the engine
// no longer stops at the same place. A leaf that merely reads like the offender leaves both where
// they were and is not the offender. From inside a member with its own UnmarshalJSON the plain
// decoder reports the next failing member with the very same text, because its offsets are the
// member's own; the engine, which counts from the start of the document, then tells them apart.
//
// Positions are compared in the coordinates of cur. The splice makes trial longer or shorter, and
// everything behind the leaf moves by that difference: a leaf in front of the offender, changed
// to no effect, made the very same error come from an offset one byte further on, which used to
// pass for an advance (and cost a pass, up to the bound, for every such look-alike). The offset
// of an error the decoder reports for itself counts from the start of the document, so it moves
// with the leaf; the offset inside the error of a member's own method counts from the member's
// bytes and is moved only when the leaf lies inside the member.
func (r *repairer) advanced(cur, trial []byte, start, end int64, problem typeProblem, next error) bool {
	p2, ok := classifyTypeError(next)
	if !ok {
		return true // solved, or another kind of problem is reported now
	}
	a, b := p2.ute, problem.ute
	if a.Value != b.Value || a.Type != b.Type || a.Field != b.Field || a.Struct != b.Struct {
		return true
	}
	c, t := r.stop(cur), r.stop(trial)
	shift := int64(len(trial)) - int64(len(cur))
	moved := func(x int64) int64 {
		if x >= end {
			return x + shift
		}
		return x
	}
	if c.pointer != t.pointer || c.goType != t.goType || c.errText != t.errText || t.offset != moved(c.offset) ||
		c.methodErr != t.methodErr {
		return true
	}
	if c.methodErr {
		// The offset inside the error a method returned counts from the member's own bytes, which
		// start where the engine stops.
		return c.methodField != t.methodField || t.methodOffset != moved(c.offset+c.methodOffset)-moved(c.offset)
	}
	return a.Offset != moved(b.Offset)
}

// engineStop is where the engine stops on a document: the member it names, the offset of the
// offending token, the Go type and the error. For an error a member's own method returned, the
// path and offset inside that error, which count from the member's own bytes.
type engineStop struct {
	pointer      jsontext.Pointer
	offset       int64
	goType       reflect.Type
	errText      string
	methodErr    bool
	methodOffset int64
	methodField  string
}

// stop describes where the engine stops on cur: the member, the offset, the type and the error,
// down to the offset inside an error a method returned.
func (r *repairer) stop(cur []byte) engineStop {
	serr, err := r.engineError(cur)
	if serr == nil {
		return engineStop{errText: fmt.Sprint(err)}
	}
	s := engineStop{pointer: serr.JSONPointer, offset: serr.ByteOffset, goType: serr.GoType, errText: serr.Err.Error()}
	var ute *json.UnmarshalTypeError
	if errors.As(serr.Err, &ute) {
		s.methodErr, s.methodOffset, s.methodField = true, ute.Offset, ute.Field
	}
	return s
}

// spliceLeaf replaces the bytes of the offending literal in cur with its replacement, leaving
// every other byte of the document as it was (formatting, key order and repeated keys included).
// ok is false when the error does not pin the literal's bytes exactly.
func spliceLeaf(cur []byte, serr *jsonv2.SemanticError, problem typeProblem) ([]byte, bool) {
	val := serr.JSONValue
	start := serr.ByteOffset
	// Only a number is ever spliced, and only one whose bytes are known. For a kind mismatch
	// (number into a string field) the engine reports no value at all, just the offset of the
	// offending token, so trusting the offset alone could cut bytes that are not the literal.
	if problem.literal == "" || len(val) == 0 {
		return nil, false
	}
	switch serr.JSONKind {
	case jsontext.KindNumber: // a bare number token
		if string(val) != problem.literal {
			return nil, false
		}
	case jsontext.KindString:
		// A quoted token is either the value of a `,string` field or an object KEY (told apart
		// below). Its literal is the token's decoded text, which may be written with escapes
		// ("1.5" for 1.5): the comparison is made on that text, while the bytes that get
		// replaced are the token's own.
		if len(val) < 2 || val[0] != '"' || val[len(val)-1] != '"' {
			return nil, false
		}
		text, _ := jsontext.AppendUnquote(nil, val)
		if string(text) != problem.literal {
			return nil, false
		}
	default:
		return nil, false
	}
	if start < 0 || start > int64(len(cur)) || int64(len(val)) > int64(len(cur))-start {
		return nil, false
	}
	if !bytes.Equal(cur[start:start+int64(len(val))], val) {
		return nil, false
	}
	quoted := serr.JSONKind == jsontext.KindString
	if quoted && objectKeyAt(cur, serr) {
		return nil, false
	}
	return splice(cur, start, start+int64(len(val)), leafReplacement(quoted, problem)), true
}

// objectKeyAt reports whether the token serr points at in cur is an object KEY rather than a
// value. The engine reports a map key it could not convert (map[int64]string keyed by "lots")
// with the same kind and offset as the value of a `,string` field, and the token's own text
// cannot tell them apart: with {"m":{"lots":"lots"}} the key and the value are the same string,
// so a check that looked up the pointer and compared the member's value to the literal let the
// KEY through and cut it. The document's syntax settles it instead: in JSON the token that
// introduces a member is the only string token followed by a colon. ok is false when serr does
// not sit on a string token of cur.
func objectKeyAt(cur []byte, serr *jsonv2.SemanticError) bool {
	val := serr.JSONValue
	if serr.JSONKind != jsontext.KindString || len(val) < 2 || val[0] != '"' || val[len(val)-1] != '"' {
		return false
	}
	start, end := serr.ByteOffset, serr.ByteOffset+int64(len(val))
	if start < 0 || end > int64(len(cur)) || !bytes.Equal(cur[start:end], val) {
		return false
	}
	for i := int(end); i < len(cur); i++ {
		switch cur[i] {
		case ' ', '\t', '\n', '\r':
			continue
		case ':':
			return true
		}
		break
	}
	return false
}

// leafSpan is where one scalar value sits in a document: its bytes are cur[start:end].
type leafSpan struct {
	start, end int64
	quoted     bool // a string token, so the value of a `,string` field
}

// walkLeaves reads cur, a syntactically valid JSON document, and calls visit for every number
// and string VALUE, in document order, with the path from the root to it and its raw bytes. A
// member NAME is not a value and is not reported, so an object key can never be picked. visit
// returns true to stop the walk. The path and the bytes are only valid during the call.
// err is non-nil only for a document the walk cannot read.
func walkLeaves(cur []byte, visit func(leaf leafSpan, path []string, val jsontext.Value) bool) error {
	// As lenient as the v1 decoder that accepted cur: the document may hold repeated members
	// and invalid UTF-8.
	w := leafWalker{dec: jsontext.NewDecoder(bytes.NewReader(cur),
		jsontext.AllowDuplicateNames(true), jsontext.AllowInvalidUTF8(true)), visit: visit}
	w.value()
	return w.err
}

// leafWalker is the state of one walk: the decoder, the path of the value being read and the
// visitor.
type leafWalker struct {
	dec   *jsontext.Decoder
	path  []string
	visit func(leaf leafSpan, path []string, val jsontext.Value) bool
	err   error
}

// value reads the next value, and everything under it, and reports whether the walk stops here.
func (w *leafWalker) value() bool {
	kind := w.dec.PeekKind()
	switch kind {
	case jsontext.KindBeginObject, jsontext.KindBeginArray:
		if _, err := w.dec.ReadToken(); err != nil {
			w.err = err
			return true
		}
		object := kind == jsontext.KindBeginObject
		closing := jsontext.KindEndArray
		if object {
			closing = jsontext.KindEndObject
		}
		for i := 0; w.dec.PeekKind() != closing; i++ {
			if object {
				tok, err := w.dec.ReadToken() // the member name
				if err != nil {
					w.err = err
					return true
				}
				w.path = append(w.path, tok.String())
			} else {
				w.path = append(w.path, strconv.Itoa(i))
			}
			stop := w.value()
			w.path = w.path[:len(w.path)-1]
			if stop {
				return true
			}
		}
		if _, err := w.dec.ReadToken(); err != nil { // the closing bracket
			w.err = err
			return true
		}
		return false
	case jsontext.KindString, jsontext.KindNumber:
		val, err := w.dec.ReadValue()
		if err != nil {
			w.err = err
			return true
		}
		end := w.dec.InputOffset()
		return w.visit(leafSpan{start: end - int64(len(val)), end: end, quoted: kind == jsontext.KindString}, w.path, val)
	default: // null, true or false; or a byte the walk cannot read
		if _, err := w.dec.ReadValue(); err != nil {
			w.err = err
			return true
		}
		return false
	}
}

// leafHolds reports whether the value at leaf is the offending literal: the digits themselves for
// a number token, the decoded text for a quoted one.
func leafHolds(leaf leafSpan, val jsontext.Value, literal string) bool {
	if !leaf.quoted {
		return string(val) == literal
	}
	if len(val) < 2 {
		return false
	}
	text, _ := jsontext.AppendUnquote(nil, val)
	return string(text) == literal
}

// leafReplacement is what takes the place of an offending leaf: null, or the same number written
// as a plain integer when the destination is an integer type and the value is a whole number that
// fits. A quoted leaf, the value of a `,string` field, stays quoted because its field accepts
// nothing else.
func leafReplacement(quoted bool, problem typeProblem) string {
	repl := "null"
	if lit := integralLiteralForType(problem.literal, problem.ute.Type); lit != "" {
		if quoted {
			lit = `"` + lit + `"`
		}
		repl = lit
	}
	return repl
}

// splice returns a copy of cur with the bytes [start:end) replaced by repl.
func splice(cur []byte, start, end int64, repl string) []byte {
	out := make([]byte, 0, int64(len(cur))+int64(len(repl))-(end-start))
	out = append(out, cur[:start]...)
	out = append(out, repl...)
	return append(out, cur[end:]...)
}

// tokensOf lists the tokens of a JSON pointer, one per member or element.
func tokensOf(p jsontext.Pointer) []string {
	var tokens []string
	for tok := range p.Tokens() {
		tokens = append(tokens, tok)
	}
	return tokens
}

// joinTokens spells a token path the way UnmarshalTypeError.Field spells it: every token kept
// in its RFC 6901 escaped form ("~0", "~1"), joined with '.'.
func joinTokens(tokens []string) string {
	var sb strings.Builder
	for i, tok := range tokens {
		if i > 0 {
			sb.WriteByte('.')
		}
		sb.WriteString(strings.ReplaceAll(strings.ReplaceAll(tok, "~", "~0"), "/", "~1"))
	}
	return sb.String()
}

// integralLiteralForType re-encodes literal as a plain integer that fits t, or returns "" when t
// is not an integer type, the literal is not a whole number, or the value does not fit t.
func integralLiteralForType(literal string, t reflect.Type) string {
	if t == nil || !isIntegerGoKind(t.Kind()) {
		return ""
	}
	d, ok := parseExactDecimal(literal)
	if !ok {
		return ""
	}
	out := d.integral()
	if out == "" {
		return ""
	}
	switch t.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		if _, err := strconv.ParseInt(out, 10, t.Bits()); err != nil {
			return ""
		}
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		// "-0.0" is zero and fits; any other negative value does not.
		if d.neg && d.digits != "" {
			return ""
		}
		if _, err := strconv.ParseUint(out, 10, t.Bits()); err != nil {
			return ""
		}
	}
	return out
}

// maxExponent bounds the decimal exponent of a literal that is worth taking apart. Any value
// with a larger exponent overflows every fixed-size Go integer anyway, so it becomes null
// without being expanded, and a tiny one is not a whole number unless it is zero.
const maxExponent = 400

// exactDecimal is a JSON number literal taken apart exactly, with no rounding:
// value = sign * digits * 10^exp, where digits has no leading zeros and is "" for zero.
type exactDecimal struct {
	neg    bool
	digits string
	exp    int
}

// parseExactDecimal takes apart a bare JSON number literal (-?digits(.digits)?([eE][+-]?digits)?),
// or reports ok == false for anything else (hex, "1/2", underscores, NaN) and for exponents
// beyond maxExponent. Nothing is converted to a float, so 9007199254740993.0 survives intact.
func parseExactDecimal(s string) (exactDecimal, bool) {
	if len(s) == 0 {
		return exactDecimal{}, false
	}
	var d exactDecimal
	i := 0
	if s[i] == '-' {
		d.neg = true
		i++
	}
	start := i
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	intDigits := s[start:i]
	fracDigits := ""
	dot := false
	if i < len(s) && s[i] == '.' {
		dot = true
		i++
		start = i
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			i++
		}
		fracDigits = s[start:i]
	}
	if len(intDigits) == 0 || (dot && len(fracDigits) == 0) {
		return exactDecimal{}, false
	}
	// Every fraction digit lowers the power of ten by one.
	d.exp = -len(fracDigits)
	if i < len(s) && (s[i] == 'e' || s[i] == 'E') {
		i++
		negExp := false
		if i < len(s) && (s[i] == '+' || s[i] == '-') {
			negExp = s[i] == '-'
			i++
		}
		e, count := 0, 0
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			// Stop accumulating once clearly beyond maxExponent: no overflow, no big numbers.
			if e <= maxExponent {
				e = e*10 + int(s[i]-'0')
			}
			count++
			i++
		}
		if count == 0 {
			return exactDecimal{}, false
		}
		if negExp {
			e = -e
		}
		d.exp += e
	}
	if i != len(s) || d.exp > maxExponent || d.exp < -maxExponent {
		return exactDecimal{}, false
	}
	d.digits = strings.TrimLeft(intDigits+fracDigits, "0")
	return d, true
}

// integral returns the value as a plain integer literal when it is a whole number, or "".
func (d exactDecimal) integral() string {
	if d.digits == "" {
		return "0" // every form of zero, including "-0.0"
	}
	var out string
	if d.exp >= 0 {
		out = d.digits + strings.Repeat("0", d.exp)
	} else {
		cut := -d.exp
		// A whole number only if every digit the negative exponent cuts off is zero.
		if cut >= len(d.digits) || strings.Trim(d.digits[len(d.digits)-cut:], "0") != "" {
			return ""
		}
		out = d.digits[:len(d.digits)-cut]
	}
	if d.neg {
		return "-" + out
	}
	return out
}
