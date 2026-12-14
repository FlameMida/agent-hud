package hostjson

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	jsonv2 "encoding/json/v2"

	"encoding/json/jsontext"
)

// This file is about the repairer itself, in its own terms: what each of its steps makes of what
// the two decoders report, and what each step is charged. The tests that go through Unmarshal
// cannot see most of it, because the repair has a second way round almost every refusal (a leaf
// the engine will not splice is walked for, a leaf the plain decoder reports from a member of its
// own is told apart by the engine), so a wrong verdict often costs a pass, or a read, and changes
// nothing else. Here the verdicts and the cost are read directly.

// dottedForwarding is a member with its own UnmarshalJSON under which a flat key "a.b" reads
// exactly like the nested leaf a -> b: the two spell the same path in its error.
type dottedForwarding struct {
	A struct {
		B int64 `json:"b"`
	} `json:"a"`
}

func (d *dottedForwarding) UnmarshalJSON(b []byte) error {
	type plain dottedForwarding
	var p plain
	if err := json.Unmarshal(b, &p); err != nil {
		return err
	}
	*d = dottedForwarding(p)
	return nil
}

// mapForwarding forwards for a map, so that the keys of an object are compared the way the plain
// decoder spells them in an error: with a slash escaped as "~1" and a tilde as "~0".
type mapForwarding map[string]int64

func (m *mapForwarding) UnmarshalJSON(b []byte) error {
	return json.Unmarshal(b, (*map[string]int64)(m))
}

// quotedForwarding forwards for an object with a `,string` field.
type quotedForwarding struct {
	Q int64 `json:"q,string"`
}

func (q *quotedForwarding) UnmarshalJSON(b []byte) error {
	type plain quotedForwarding
	var p plain
	if err := json.Unmarshal(b, &p); err != nil {
		return err
	}
	*q = quotedForwarding(p)
	return nil
}

// picky is a member whose own UnmarshalJSON returns the decoder's error for a bare number
// verbatim, and refuses null. Its Go type is a struct, so the engine must leave the member alone.
type picky struct{ n int64 }

func (p *picky) UnmarshalJSON(b []byte) error {
	if string(b) == "null" {
		return errors.New("picky: null is not a number")
	}
	return json.Unmarshal(b, &p.n)
}

// plainProblem returns what the plain decoder reports for raw decoded into a new value of typ,
// as a typeProblem.
func plainProblem(t *testing.T, raw string, typ reflect.Type) typeProblem {
	t.Helper()
	problem, ok := classifyTypeError(json.Unmarshal([]byte(raw), reflect.New(typ).Interface()))
	if !ok {
		t.Fatalf("the plain decoder must report a numeric problem for %s", raw)
	}
	return problem
}

// nth returns where the occ-th occurrence of lit starts in s.
func nth(t *testing.T, s, lit string, occ int) int64 {
	t.Helper()
	at := 0
	for i := 0; ; i++ {
		j := strings.Index(s[at:], lit)
		if j < 0 {
			t.Fatalf("%s: no %dth occurrence of %s", s, occ, lit)
		}
		if i == occ {
			return int64(at + j)
		}
		at += j + len(lit)
	}
}

// TestEngineProblemReportsThePlainDecodersProblem pins what the repair makes of the engine's
// error. For a numeric leaf it is the very problem the plain decoder reports for the same
// document, the field path and the offset included, so that a document is repaired the same way
// whichever decoder drives: the offset is the one just past the offending token, a quoted number
// is reported by its decoded text, and a key with a slash in it is spelled as the plain decoder
// spells it.
func TestEngineProblemReportsThePlainDecodersProblem(t *testing.T) {
	type intField struct {
		A int64 `json:"a"`
	}
	type quoted struct {
		Q int64 `json:"q,string"`
	}
	type slashed struct {
		M map[string]int64 `json:"m"`
	}
	for _, tc := range []struct {
		name string
		raw  string
		typ  reflect.Type
	}{
		{"a fraction", `{"a":1.5}`, reflect.TypeFor[intField]()},
		{"a whole number", `{"a":50000.0}`, reflect.TypeFor[intField]()},
		{"an overflow", `{"a":1e400}`, reflect.TypeFor[intField]()},
		{"an array element", `[1.5]`, reflect.TypeFor[[]int64]()},
		{"a quoted number", `{"q":"1.5"}`, reflect.TypeFor[quoted]()},
		{"a quoted number written with an escape", `{"q":"1\u002e5"}`, reflect.TypeFor[quoted]()},
		{"a key with a slash", `{"m":{"a/b":1.5}}`, reflect.TypeFor[slashed]()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := []byte(tc.raw)
			want := mustTypeErr(t, raw, reflect.New(tc.typ).Interface())
			r := newRepairer(tc.typ)
			serr, _ := r.engineError(raw)
			problem, ok := engineProblem(raw, serr)
			if !ok {
				t.Fatalf("engineProblem refused %s: %+v", raw, serr)
			}
			got := problem.ute
			if got.Value != want.Value || got.Type != want.Type || got.Field != want.Field || got.Offset != want.Offset {
				t.Errorf("engine problem: value %q, type %v, field %q, offset %d; the plain decoder reports value %q, type %v, field %q, offset %d",
					got.Value, got.Type, got.Field, got.Offset, want.Value, want.Type, want.Field, want.Offset)
			}
			if problem.literal == "" || "number "+problem.literal != want.Value {
				t.Errorf("literal = %q, want the literal of %q", problem.literal, want.Value)
			}
		})
	}
}

// TestEngineProblemRefusesEverythingElse: the engine stops on more than numeric leaves, and only
// a numeric leaf whose Go type is numeric may be spliced. The seam facts are the standard
// library's (Go 1.27.4): a value of the wrong KIND comes with no wrapped error and no JSONValue,
// whatever the token was. They are asserted so that a toolchain that changes them is noticed.
func TestEngineProblemRefusesEverythingElse(t *testing.T) {
	type doc struct {
		A int64       `json:"a"`
		S string      `json:"s"`
		B bool        `json:"b"`
		O struct{}    `json:"o"`
		C *forwarding `json:"c"`
		P *picky      `json:"p"`
	}
	type keyed struct {
		M map[int64]int64 `json:"m"`
	}
	docT, keyedT := reflect.TypeFor[doc](), reflect.TypeFor[keyed]()
	for _, tc := range []struct {
		name string
		raw  string
		typ  reflect.Type
	}{
		{"a number where a string is expected", `{"a":"x"}`, docT},
		{"a number where a string is expected, unquoted", `{"s":1.5}`, docT},
		{"a number where a bool is expected", `{"b":1.5}`, docT},
		{"a number where a struct is expected", `{"o":1.5}`, docT},
		{"a map key the key type cannot take", `{"m":{"7.5":1}}`, keyedT},
		{"a member with its own UnmarshalJSON, an object", `{"c":{"x":1.5}}`, docT},
		{"a member with its own UnmarshalJSON, a bare number", `{"p":1.5}`, docT},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := []byte(tc.raw)
			r := newRepairer(tc.typ)
			serr, _ := r.engineError(raw)
			if serr == nil {
				t.Fatalf("the engine must stop on %s", raw)
			}
			if problem, ok := engineProblem(raw, serr); ok {
				t.Errorf("engineProblem took %s for a numeric leaf: %+v", raw, problem.ute)
			}
		})
	}
	// The seams. A kind mismatch carries no wrapped error and no JSONValue at all. (An empty
	// jsontext.Value prints as "null", which is what the engine could have assigned, not bytes
	// of the document: the format is not a sign that the token was read.) A member whose own
	// method failed carries that method's error, verbatim, and no JSONValue either.
	r := newRepairer(docT)
	for _, tc := range []struct {
		raw   string       // the document the engine stops on
		inner func() error // what the member's method returns for its own bytes; nil for a kind mismatch
	}{
		{`{"a":"x"}`, nil},
		{`{"c":{"x":1.5}}`, func() error { return json.Unmarshal([]byte(`{"x":1.5}`), new(forwarding)) }},
		{`{"p":1.5}`, func() error { var p picky; return json.Unmarshal([]byte(`1.5`), &p.n) }},
	} {
		serr, _ := r.engineError([]byte(tc.raw))
		if serr == nil {
			t.Errorf("the engine must stop on %s", tc.raw)
			continue
		}
		if tc.inner == nil {
			if serr.Err != nil {
				t.Errorf("%s: a kind mismatch wraps %v; want no wrapped error", tc.raw, serr.Err)
			}
		} else if serr.Err == nil || serr.Err.Error() != tc.inner().Error() {
			t.Errorf("%s: the engine wraps %v; want the method's own error %v", tc.raw, serr.Err, tc.inner())
		}
		if len(serr.JSONValue) != 0 {
			t.Errorf("%s: JSONValue %x; want none", tc.raw, []byte(serr.JSONValue))
		}
	}
	// A clean decode has nothing to report, and neither has a missing error.
	raw := []byte(`{"a":1}`)
	if clean, _ := r.engineError(raw); clean != nil {
		t.Errorf("engineError(%s) = %+v, want nil", raw, clean)
	}
	if _, ok := engineProblem(raw, nil); ok {
		t.Error("engineProblem(nil) = ok, want refused")
	}
}

// TestEngineProblemRefusesWhatTheEngineDoesNotReport reads the seam checks on their own, on a
// report built by hand: the engine of this toolchain never lets one of them be the only sign of
// a stop that is not a numeric leaf's. A report with no error to wrap, one with a value but for
// a type that is not numeric, and one with no value at all are refused; one with all three is
// turned into the plain decoder's problem, wherever it came from.
func TestEngineProblemRefusesWhatTheEngineDoesNotReport(t *testing.T) {
	intT := reflect.TypeFor[int64]()
	report := func(err error, typ reflect.Type, val jsontext.Value) *jsonv2.SemanticError {
		return &jsonv2.SemanticError{
			Err:         err,
			JSONPointer: jsontext.Pointer("/k/a"),
			JSONKind:    jsontext.KindNumber,
			GoType:      typ,
			JSONValue:   val,
			ByteOffset:  13,
		}
	}
	for _, tc := range []struct {
		name   string
		report *jsonv2.SemanticError
		want   bool
	}{
		{"no error to wrap", report(nil, intT, jsontext.Value("1.5")), false},
		{"a value, but for a type that is not numeric", report(errors.New("method"), reflect.TypeFor[string](), jsontext.Value("1.5")), false},
		{"an error and a numeric type, but no value", report(errors.New("method"), intT, nil), false},
		{"a report with all three", report(errors.New("invalid syntax"), intT, jsontext.Value("1.5")), true},
	} {
		problem, ok := engineProblem([]byte(`{"k":{"a":1.5}}`), tc.report)
		if ok != tc.want {
			t.Errorf("%s: ok = %v, want %v", tc.name, ok, tc.want)
			continue
		}
		if ok && (problem.literal != "1.5" || problem.ute.Offset != 16 || problem.ute.Field != "k.a") {
			t.Errorf("%s: literal %q, %+v; want literal 1.5, offset 16, field k.a", tc.name, problem.literal, problem.ute)
		}
	}
}

// TestUnmarshalerBaseNamesOnlyTheMemberOfTheProblem: the walk below a member with its own
// UnmarshalJSON starts there because the engine's error wraps the very error the plain decoder
// reported. Another error, the decoder's own, or no error at all names no member.
func TestUnmarshalerBaseNamesOnlyTheMemberOfTheProblem(t *testing.T) {
	type doc struct {
		C *forwarding `json:"c"`
	}
	docT := reflect.TypeFor[doc]()
	raw := []byte(`{"c":{"x":1.5}}`)
	problem := plainProblem(t, string(raw), docT)
	r := newRepairer(docT)
	serr, _ := r.engineError(raw)
	if base, ok := unmarshalerBase(serr, problem); !ok || !equalStrings(base, []string{"c"}) {
		t.Errorf("unmarshalerBase = %q, %v; want [c], true", base, ok)
	}
	// The engine's error is for another literal: not the problem's.
	other := mustTypeErr(t, []byte(`{"c":{"x":2.5}}`), new(doc))
	if base, ok := unmarshalerBase(serr, typeProblem{ute: other, literal: "2.5"}); ok {
		t.Errorf("unmarshalerBase matched a problem the engine did not report: %q", base)
	}
	// The decoder's own error: the engine's error wraps no UnmarshalTypeError.
	ownT := reflect.TypeFor[struct {
		X int64 `json:"x"`
	}]()
	ownRaw := []byte(`{"x":1.5}`)
	own := plainProblem(t, string(ownRaw), ownT)
	serr, _ = r.engineError(ownRaw)
	if base, ok := unmarshalerBase(serr, own); ok {
		t.Errorf("unmarshalerBase = %q for the decoder's own error, want refused", base)
	}
	if base, ok := unmarshalerBase(nil, problem); ok {
		t.Errorf("unmarshalerBase(nil) = %q, want refused", base)
	}
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// TestAdvancedReadsTheSameErrorAtTheSamePlace is the heart of the walk: changing a leaf counts
// only when the decoders' view of the document moved. The table holds the case each comparison in
// advanced is there for. cur is the document, trial what it becomes when one leaf is replaced,
// and next is the plain decoder's error for trial; the verdict is read directly.
//
// Coordinates matter twice over: a splice moves everything behind it, so offsets are compared
// where the leaf has moved them, and the offset inside the error of a member's own method counts
// from the member's bytes, which do not move when the splice lies outside the member.
//
// The plain decoder's own errors are driven by the engine on this toolchain: it reports a bad
// value before anything else, so the walk never sees them (see engineProblem). Their rows are
// here for the comparison they pin. The last real one has the engine stop at the second bad
// value; the two constructed ones give the function errors of other documents, with both
// documents decoding for the engine, so that only the plain decoder's offset tells them apart.
func TestAdvancedReadsTheSameErrorAtTheSamePlace(t *testing.T) {
	type docF struct {
		C *forwarding `json:"c"`
	}
	type docD struct {
		P string            `json:"p"`
		C *dottedForwarding `json:"c"`
	}
	type docN struct {
		N float64     `json:"n"`
		C *forwarding `json:"c"`
	}
	type docTwo struct {
		C *forwarding `json:"c"`
		D *forwarding `json:"d"`
	}
	type docK struct {
		A int64 `json:"a"`
		B int64 `json:"b"`
	}
	// docFold has a field whose name "a" another member, "A", folds onto.
	type docFold struct {
		A int64 `json:"a"`
		B int64 `json:"b"`
	}
	// For the two constructed rows: errors the plain decoder reports for other documents of the
	// same type, and documents the engine decodes, so that only the plain decoder has a say.
	type docB struct {
		B int64 `json:"b"`
	}
	docBT := reflect.TypeFor[docB]()
	// The padding puts the member far into the document, so that the offender's offset inside
	// the member's own bytes is a smaller number than the look-alike's offset in the document.
	pad := strings.Repeat("x", 700)
	padded := `{"p":"` + pad + `","c":{"a.b":1.5,"a":{"b":1.5}}}`
	for _, tc := range []struct {
		name       string
		typ        reflect.Type
		cur, trial string
		occ        int // which occurrence of 1.5 in cur is the leaf changed
		want       bool
		why        string
		// problem and next, when set, are other documents whose plain errors stand in for the
		// ones of cur and trial.
		problem, next string
	}{
		{
			name: "a member: the offender, and the document decodes",
			typ:  reflect.TypeFor[docF](),
			cur:  `{"c":{"x":1.5}}`, trial: `{"c":{"x":null}}`,
			want: true, why: "solved",
		},
		{
			name: "a member: a leaf behind the offender",
			typ:  reflect.TypeFor[docF](),
			cur:  `{"c":{"x":1.5,"y":1.5}}`, trial: `{"c":{"x":1.5,"y":null}}`, occ: 1,
			want: false, why: "the same error at the same place",
		},
		{
			name: "a member: the same field repeated, the first fixed",
			typ:  reflect.TypeFor[docF](),
			cur:  `{"c":{"x":1.5,"x":1.5}}`, trial: `{"c":{"x":null,"x":1.5}}`,
			want: true, why: "the same error from one token further on",
		},
		{
			name: "a member: the same field repeated, the second changed first",
			typ:  reflect.TypeFor[docF](),
			cur:  `{"c":{"x":1.5,"x":1.5}}`, trial: `{"c":{"x":1.5,"x":null}}`, occ: 1,
			want: false, why: "the first still fails where it did",
		},
		{
			name: "a member: a look-alike inside the member, in front of the offender",
			typ:  reflect.TypeFor[docD](),
			cur:  padded, trial: strings.Replace(padded, `"a.b":1.5`, `"a.b":null`, 1),
			want: false, why: "the look-alike moved the offender by one byte, inside the member",
		},
		{
			name: "a member: a look-alike in front of the member",
			typ:  reflect.TypeFor[docN](),
			cur:  `{"n":1.5,"c":{"x":1.5}}`, trial: `{"n":null,"c":{"x":1.5}}`,
			want: false, why: "the member moved, its error did not",
		},
		{
			name: "a member: the failing member moves to the next",
			typ:  reflect.TypeFor[docTwo](),
			cur:  `{"c":{"x":1.5},"d":{"x":1.5}}`, trial: `{"c":{"x":null},"d":{"x":1.5}}`,
			want: true, why: "the same text, but from another member",
		},
		{
			name: "a member: the failing occurrence moves to the repeat",
			typ:  reflect.TypeFor[docF](),
			cur:  `{"c":{"x":1.5},"c":{"x":1.5}}`, trial: `{"c":{"x":null},"c":{"x":1.5}}`,
			want: true, why: "the same member name, another occurrence",
		},
		{
			name: "the decoder's own: a leaf behind the offender",
			typ:  reflect.TypeFor[docK](),
			cur:  `{"a":1.5,"b":1.5}`, trial: `{"a":1.5,"b":null}`, occ: 1,
			want: false, why: "the same error at the same place",
		},
		{
			name: "the decoder's own: a look-alike in front of the offender",
			typ:  reflect.TypeFor[docK](),
			cur:  `{"a.b":1.5,"a":1.5}`, trial: `{"a.b":null,"a":1.5}`,
			want: false, why: "the look-alike moved the offender by one byte",
		},
		{
			name: "the decoder's own: the same member repeated, the first fixed",
			typ:  reflect.TypeFor[docK](),
			cur:  `{"a":1.5,"a":1.5}`, trial: `{"a":null,"a":1.5}`,
			want: true, why: "the engine now stops at the second occurrence",
		},
		{
			name: "the decoder's own behind a folded name: the first bad value fixed",
			typ:  reflect.TypeFor[docFold](),
			cur:  `{"A":2,"a":1.5,"a":1.5}`, trial: `{"A":2,"a":null,"a":1.5}`,
			want: true, why: "the engine stops at the second bad value now",
		},
		// Constructed: on this toolchain the engine drives the decoder's own errors itself (it
		// reports a bad value before any ambiguity), so the walk never sees them; the branch is
		// kept for a toolchain whose engine refuses a name before the value. Both documents
		// decode for the engine, so only the plain decoder's errors tell the two apart.
		// The leaf is the first 0, and 0 for null is three bytes more.
		{
			name: "constructed, the decoder's own: the same error one token further on",
			typ:  docBT,
			cur:  `{"b":0}`, trial: `{"b":null}`,
			problem: `{"b":1.5}`, next: `{"b":null,"b":1.5}`,
			want: true, why: "the same error from a later token",
		},
		{
			name: "constructed, the decoder's own: a look-alike in front of the offender",
			typ:  docBT,
			cur:  `{"b":0,"b":0}`, trial: `{"b":null,"b":0}`,
			problem: `{"b":0,"b":1.5}`, next: `{"b":null,"b":1.5}`,
			want: false, why: "the error moved with the look-alike: the same place",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			from, to := tc.cur, tc.trial
			var start, end int64
			if tc.problem != "" {
				// The leaf changed is the first 0; the errors are those of other documents.
				from, to = tc.problem, tc.next
				start, end = nth(t, tc.cur, "0", 0), nth(t, tc.cur, "0", 0)+1
			} else {
				start, end = nth(t, tc.cur, "1.5", tc.occ), nth(t, tc.cur, "1.5", tc.occ)+3
			}
			problem := plainProblem(t, from, tc.typ)
			next := json.Unmarshal([]byte(to), reflect.New(tc.typ).Interface())
			r := newRepairer(tc.typ)
			if got := r.advanced([]byte(tc.cur), []byte(tc.trial), start, end, problem, next); got != tc.want {
				t.Errorf("advanced = %v, want %v (%s)\n cur   %s\n trial %s\n next  %v", got, tc.want, tc.why, tc.cur, tc.trial, next)
			}
		})
	}
}

// TestLocateSkipsALookALikeBehindAForwardingMember: under a member with its own UnmarshalJSON the
// error's path is relative to the member, so a flat key "a.b" reads like the nested leaf a -> b.
// The walk used to take the first leaf that spelled the path for the offender whenever a splice
// made the same error come from an offset one byte further on, and the repair then spent one pass
// per look-alike.
func TestLocateSkipsALookALikeBehindAForwardingMember(t *testing.T) {
	type doc struct {
		P string            `json:"p"`
		C *dottedForwarding `json:"c"`
	}
	docT := reflect.TypeFor[doc]()
	for _, pad := range []int{0, 20, 700} {
		raw := `{"p":"` + strings.Repeat("x", pad) + `","c":{"a.b":1.5,"a":{"b":1.5}}}`
		problem := plainProblem(t, raw, docT)
		r := newRepairer(docT)
		fixed, next := r.locate([]byte(raw), problem)
		want := `{"p":"` + strings.Repeat("x", pad) + `","c":{"a.b":1.5,"a":{"b":null}}}`
		if string(fixed) != want || next != nil {
			t.Errorf("pad %d: locate = %s, %v; want %s, <nil>", pad, fixed, next, want)
		}
	}
}

// TestUnmarshalLookAlikesDoNotCostAPass is the same through Unmarshal: a look-alike is tried and
// refused, and costs a read, but never a pass. With one pass spent per look-alike, maxPasses of
// them in front of the offender used up every pass and the document was reported unrepaired.
func TestUnmarshalLookAlikesDoNotCostAPass(t *testing.T) {
	type doc struct {
		P string            `json:"p"`
		C *dottedForwarding `json:"c"`
	}
	pad := strings.Repeat("x", 700)
	for _, n := range []int{1, 3, maxPasses, maxPasses + 1} {
		var b strings.Builder
		b.WriteString(`{"p":"` + pad + `","c":{`)
		for i := 0; i < n; i++ {
			b.WriteString(`"a.b":1.5,`)
		}
		b.WriteString(`"a":{"b":1.5}}}`)
		var v doc
		if err := Unmarshal([]byte(b.String()), &v); err != nil {
			t.Errorf("%d look-alikes: Unmarshal = %v, want repaired", n, err)
		}
	}
}

// TestUnmarshalRepairsBehindRepeatedForwardingMembers: each failing member with its own
// UnmarshalJSON reports the very same error, with an offset of its own, so they are told apart by
// where they lie.
func TestUnmarshalRepairsBehindRepeatedForwardingMembers(t *testing.T) {
	type doc struct {
		C *forwarding `json:"c"`
		D *forwarding `json:"d"`
	}
	for _, raw := range []string{
		`{"c":{"x":1.5},"c":{"x":1.5}}`,
		`{"c":{"x":1.5},"d":{"x":1.5}}`,
		`{"c":{"x":1.5,"x":1.5}}`,
	} {
		var v doc
		if err := Unmarshal([]byte(raw), &v); err != nil {
			t.Errorf("Unmarshal(%s) = %v, want repaired", raw, err)
		}
	}
}

// TestUnmarshalWalksBehindInvalidUTF8: the walk reads the document as leniently as the decoder
// that accepted it. A string the host wrote with a byte that is not UTF-8 is no reason to stop
// looking for the offending leaf behind it.
func TestUnmarshalWalksBehindInvalidUTF8(t *testing.T) {
	type doc struct {
		S string      `json:"s"`
		C *forwarding `json:"c"`
	}
	// "\xff" spelled as a JSON escape is not valid JSON, so the byte itself is put in the document.
	raw := strings.ReplaceAll(`{"s":"?","c":{"x":1.5}}`, "?", string([]byte{0xff}))
	var v doc
	if err := Unmarshal([]byte(raw), &v); err != nil {
		t.Errorf("Unmarshal = %v, want repaired", err)
	}
	if v.C == nil || v.C.X != 0 {
		t.Errorf("got %+v, want the member decoded with the leaf null", v)
	}
	// The walk reports the same leaves around the byte.
	var paths []string
	if err := walkLeaves([]byte(raw), func(leaf leafSpan, path []string, val jsontext.Value) bool {
		paths = append(paths, joinTokens(path)+"="+string(val))
		return false
	}); err != nil {
		t.Fatalf("walkLeaves = %v, want no error", err)
	}
	if len(paths) != 2 || paths[1] != "c.x=1.5" {
		t.Errorf("leaves = %q, want the string and the number", paths)
	}
}

// TestWalkLeavesReportsWhatItCannotRead: a walk that cannot read the document stops and says so.
// It is never given such a document by the repair, which only walks what a decoder accepted, but
// a silent nil would make a caller take an empty walk for a document without leaves.
func TestWalkLeavesReportsWhatItCannotRead(t *testing.T) {
	for _, raw := range []string{`{"a":1`, `[1,]`, `{"a":01}`, `nul`, ``} {
		visits := 0
		err := walkLeaves([]byte(raw), func(leaf leafSpan, path []string, val jsontext.Value) bool {
			visits++
			return false
		})
		if err == nil {
			t.Errorf("walkLeaves(%q) = nil after %d leaves, want an error", raw, visits)
		}
	}
}

// TestLeafHoldsComparesTheDecodedText: a quoted leaf holds the literal when its decoded text is
// the literal, however it is written; a number leaf holds it when its digits are.
func TestLeafHoldsComparesTheDecodedText(t *testing.T) {
	for _, tc := range []struct {
		leaf    leafSpan
		val     string
		literal string
		want    bool
	}{
		{leafSpan{}, `1.5`, "1.5", true},
		{leafSpan{}, `2.5`, "1.5", false},
		{leafSpan{}, `null`, "null", true},
		{leafSpan{quoted: true}, `"1.5"`, "1.5", true},
		{leafSpan{quoted: true}, `"1\u002e5"`, "1.5", true},
		{leafSpan{quoted: true}, `"1.5"`, "2.5", false},
		{leafSpan{quoted: true}, `1.5`, "1.5", false},
	} {
		if got := leafHolds(tc.leaf, jsontext.Value(tc.val), tc.literal); got != tc.want {
			t.Errorf("leafHolds(%+v, %s, %q) = %v, want %v", tc.leaf, tc.val, tc.literal, got, tc.want)
		}
	}
}

// TestUnmarshalWalksAEscapedQuotedNumberBehindAMethod: a `,string` field behind a member with its
// own UnmarshalJSON is found by the decoded text of its token, not by the bytes as written.
func TestUnmarshalWalksAEscapedQuotedNumberBehindAMethod(t *testing.T) {
	type doc struct {
		C *quotedForwarding `json:"c"`
	}
	for _, raw := range []string{`{"c":{"q":"1.5"}}`, `{"c":{"q":"1\u002e5"}}`} {
		var v doc
		if err := Unmarshal([]byte(raw), &v); err != nil {
			t.Errorf("Unmarshal(%s) = %v, want repaired", raw, err)
		}
	}
}

// TestUnmarshalMatchesEscapedKeysBehindAMethod: the path of a leaf is spelled the way the plain
// decoder spells it in an error, where a slash in a key is escaped as "~1" and a tilde as "~0",
// so "a/b" and "a~b" are two different leaves and each is repaired in turn.
func TestUnmarshalMatchesEscapedKeysBehindAMethod(t *testing.T) {
	type doc struct {
		C *mapForwarding `json:"c"`
	}
	for _, tc := range []struct{ raw, want string }{
		{`{"c":{"a/b":1.5,"a~b":2.5}}`, `{"c":{"a/b":null,"a~b":null}}`},
		{`{"c":{"a~b":2.5,"a/b":1.5}}`, `{"c":{"a~b":null,"a/b":null}}`},
		{`{"c":{"a.b":1.5,"a~b":2.5}}`, `{"c":{"a.b":null,"a~b":null}}`},
	} {
		r := newRepairer(reflect.TypeFor[doc]())
		cur := r.correct([]byte(tc.raw))
		if r.unsolved != nil || string(cur) != tc.want {
			t.Errorf("correct(%s) = %s, %v; want %s", tc.raw, cur, r.unsolved, tc.want)
		}
		var v doc
		if err := Unmarshal([]byte(tc.raw), &v); err != nil {
			t.Errorf("Unmarshal(%s) = %v, want repaired", tc.raw, err)
		}
	}
}

// TestUnmarshalLeavesAMethodThatRefusesNull: when the only change the repair can make is one the
// member's own method refuses, the repair reports that error, the decoder's own, and does not
// pretend the leaf was repaired. The member is a value, not a pointer: into a pointer the decoder
// turns null into nil without calling the method at all, and that IS a repair.
func TestUnmarshalLeavesAMethodThatRefusesNull(t *testing.T) {
	type doc struct {
		P picky `json:"p"`
	}
	var v doc
	err := Unmarshal([]byte(`{"p":1.5}`), &v)
	if err == nil || errText(err) != "picky: null is not a number" {
		t.Errorf("Unmarshal = %v, want the method's own error for the change", err)
	}
}

// TestSettleUsesTheDecidingDecodeOnce: the decode that writes the caller's value is used for the
// one decode that settles whether a problem is left, and never again.
func TestSettleUsesTheDecidingDecodeOnce(t *testing.T) {
	type doc struct {
		K map[string]int64 `json:"k"`
	}
	calls := 0
	r := newRepairer(reflect.TypeFor[doc]())
	r.decide = func(cur []byte) error {
		calls++
		return json.Unmarshal(cur, new(doc))
	}
	if err := r.settle([]byte(`{"k":{"a":1.5}}`)); err == nil {
		t.Fatal("settle must report the problem")
	}
	if r.decide != nil {
		t.Error("the deciding decode is still set after it was used")
	}
	if err := r.settle([]byte(`{"k":{"a":null}}`)); err != nil {
		t.Errorf("second settle = %v, want a plain decode that succeeds", err)
	}
	if calls != 1 {
		t.Errorf("the deciding decode ran %d times, want once", calls)
	}
}

// TestRepairWorkIsChargedPerRead pins the repairer's accounting in its own units, with the
// numbers derived rather than measured: every engine pass is charged what it read before it
// stopped (it decodes from byte 0 again after every splice, so the pass that finds a document
// clean is charged the whole document), a walk two bytes per byte of the document, a plain decode
// three.
func TestRepairWorkIsChargedPerRead(t *testing.T) {
	type padded struct {
		F string           `json:"f"`
		K map[string]int64 `json:"k"`
	}
	type plain struct {
		K map[string]int64 `json:"k"`
	}
	type quoted struct {
		Q int64 `json:"q,string"`
	}
	type member struct {
		C *forwarding `json:"c"`
	}
	type repeated struct {
		C *forwarding `json:"c"`
	}
	type dotted struct {
		C *dottedForwarding `json:"c"`
	}
	type keyed struct {
		M map[int64]int64 `json:"m"`
	}
	for _, tc := range []struct {
		name   string
		typ    reflect.Type
		raw    string
		work   int64
		passes int // engine passes of the engine loop (see repairer.passes); the walk's engine calls are not counted
		why    string
	}{
		{
			name: "engine: one leaf", typ: reflect.TypeFor[plain](), raw: `{"k":{"a":1.5}}`, work: 74, passes: 2,
			why: "one pass up to the leaf (10), one pass over the repaired document that finds it clean (16) and one plain decode of the result (3 x 16)",
		},
		{
			name: "engine: two leaves", typ: reflect.TypeFor[plain](), raw: `{"k":{"a":1.5,"b":2.5}}`, work: 129, passes: 3,
			why: "up to the first leaf (10), from the start up to the second (19), from the start over the repaired document (25) and one plain decode of the result (3 x 25)",
		},
		{
			name: "engine: a whole number kept", typ: reflect.TypeFor[plain](), raw: `{"k":{"a":50000.0}}`, work: 78, passes: 2,
			why: "up to the leaf (10), the shorter repaired document once (17) and one plain decode of it (3 x 17)",
		},
		{
			name: "engine: a quoted number written with an escape", typ: reflect.TypeFor[quoted](), raw: `{"q":"1\u002e5"}`, work: 45, passes: 2,
			why: "spliced by the engine, not walked for: up to the leaf (5), the shorter repaired document once (10) and one plain decode of it (3 x 10)",
		},
		{
			name: "walk: one leaf behind a method", typ: reflect.TypeFor[member](), raw: `{"c":{"x":1.5,"y":2}}`, work: 181, passes: 1,
			why: "the engine up to the member (5), a plain decode (3 x 21), the engine again (5), the walk (2 x 21) and the plain decode of the result (3 x 22)",
		},
		{
			name: "walk: a look-alike refused, then the offender", typ: reflect.TypeFor[dotted](), raw: `{"c":{"a.b":1.5,"a":{"b":1.5}}}`, work: 367, passes: 1,
			why: "as above through the walk (165), then for the look-alike its plain decode (96) and the two engine stops that refuse it (10), then the offender's plain decode (96)",
		},
		{
			name: "walk: the same field repeated inside a member", typ: reflect.TypeFor[repeated](), raw: `{"c":{"x":1.5,"x":1.5}}`, work: 335, passes: 1,
			why: "the first change leaves the same error in the member: two engine stops tell that it moved (10) on top of two walk passes",
		},
		{
			name: "a map key: refused before any walk", typ: reflect.TypeFor[keyed](), raw: `{"m":{"7.5":7.5}}`, work: 63, passes: 1,
			why: "the engine up to the key (6), a plain decode (3 x 17), and the engine again (6): no walk, although the value spells the literal",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRepairer(tc.typ)
			r.correct([]byte(tc.raw))
			if r.work != tc.work {
				t.Errorf("work = %d, want %d: %s", r.work, tc.work, tc.why)
			}
			if r.passes != tc.passes {
				t.Errorf("%d engine passes, want %d (the engine loop runs once up to what it cannot splice, then once more per leaf it splices)", r.passes, tc.passes)
			}
		})
	}
	// With padding in front every engine pass reads it: 100 bytes of it add 100 per pass, so 200
	// to the first case (two passes) and 300 to the second (three passes). The passes read 117 and
	// 123, and 117, 126 and 132, before the plain decode of the result.
	pad := strings.Repeat("x", 100)
	for _, tc := range []struct {
		raw    string
		work   int64
		passes int
	}{
		{`{"f":"` + pad + `","k":{"a":1.5}}`, 609, 2},
		{`{"f":"` + pad + `","k":{"a":1.5,"b":2.5}}`, 771, 3},
	} {
		r := newRepairer(reflect.TypeFor[padded]())
		if cur := r.correct([]byte(tc.raw)); r.unsolved != nil || r.work != tc.work || r.passes != tc.passes {
			t.Errorf("correct(%d bytes) = %s with work %d in %d passes, want work %d in %d passes", len(tc.raw), cur, r.work, r.passes, tc.work, tc.passes)
		}
	}
}

// TestUnmarshalStopsAtTheWorkBudget: the budget is read before every pass on both paths, so a
// repair that would read more than it leaves is cut off and the decoder's error for the leaf it
// did not reach is returned.
func TestUnmarshalStopsAtTheWorkBudget(t *testing.T) {
	saved := maxRepairWork
	t.Cleanup(func() { maxRepairWork = saved })

	t.Run("the engine passes", func(t *testing.T) {
		type doc struct {
			F string           `json:"f"`
			K map[string]int64 `json:"k"`
		}
		// The engine must read the padding to reach the first bad leaf, and that pass costs more
		// than the budget leaves: the second leaf is never reached.
		raw := []byte(`{"f":"` + strings.Repeat("x", 2000) + `","k":{"a":1.5,"b":2.5}}`)
		maxRepairWork = 2000
		var v doc
		if err := Unmarshal(raw, &v); err == nil || !strings.Contains(errText(err), "number 2.5") {
			t.Errorf("Unmarshal = %v, want the decoder's error for the leaf the budget cut off", err)
		}
		maxRepairWork = saved
		if err := Unmarshal(raw, &v); err != nil {
			t.Errorf("Unmarshal with the budget out of the way = %v, want repaired", err)
		}
	})
	t.Run("the walk passes", func(t *testing.T) {
		type doc struct {
			C *forwarding `json:"c"`
		}
		// One walk pass costs 168 (see TestRepairWorkIsChargedPerRead): 5 for the engine, 62 for
		// the walk, 96 for the plain decode of the trial, and 5 for the engine in locate. The
		// budget allows that pass and no more.
		raw := []byte(`{"c":{"x":1.5,"y":2.5,"z":3.5}}`)
		maxRepairWork = 150
		var v doc
		if err := Unmarshal(raw, &v); err == nil || !strings.Contains(errText(err), "number 2.5") {
			t.Errorf("Unmarshal = %v, want the decoder's error for the leaf the budget cut off", err)
		}
		maxRepairWork = saved
		if err := Unmarshal(raw, &v); err != nil {
			t.Errorf("Unmarshal with the budget out of the way = %v, want repaired", err)
		}
	})
}
