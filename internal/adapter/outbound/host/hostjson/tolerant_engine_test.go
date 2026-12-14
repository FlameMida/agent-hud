package hostjson

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

// This file pins the seam between the two decoders the repair is built on. The expectations were
// established with probes against the standard library of go.mod's toolchain (Go 1.27.4):
//
//   - encoding/json is implemented on top of encoding/json/v2. The v1 decoder keeps reading after
//     a semantic error and reports the FIRST one; its UnmarshalTypeError carries the path with the
//     tokens joined by '.' and no pointer.
//   - The engine (the same options, json.ReportErrorsWithLegacySemantics(false)) stops at the first
//     problem and returns a *jsonv2.SemanticError with the exact pointer and the offending token.
//   - Where several member names are equal under case folding, the v1 decoder reports the first
//     bad VALUE and keeps the LAST value; the engine reports the same first bad value, and stops
//     with "ambiguous object member name" once nothing else is wrong. The v1 decoder is the
//     oracle: its error decides what the document means.
//   - A member with its own UnmarshalJSON that forwards to the plain decoder returns the
//     decoder's error verbatim, with a path and offset relative to the member's own bytes. The
//     engine annotates it with the member's pointer and wraps that very error.

// forwarding is a member with its own UnmarshalJSON that forwards to the plain decoder, the way
// most such methods do: the error it returns is the decoder's own, for the member's bytes alone.
type forwarding struct {
	X int64 `json:"x"`
	Y int64 `json:"y"`
}

func (f *forwarding) UnmarshalJSON(b []byte) error {
	type plain forwarding
	var p plain
	if err := json.Unmarshal(b, &p); err != nil {
		return err
	}
	*f = forwarding(p)
	return nil
}

// appending is a destination that is not idempotent under a repeated decode: it appends.
type appending struct{ items []string }

func (a *appending) UnmarshalJSON(b []byte) error {
	var got []string
	if err := json.Unmarshal(b, &got); err != nil {
		return err
	}
	a.items = append(a.items, got...)
	return nil
}

// errText spells an error the way tests compare it.
func errText(err error) string {
	if err == nil {
		return "<nil>"
	}
	return err.Error()
}

// plainVerdict returns what json.Unmarshal reports for raw decoded into a value of v's type.
func plainVerdict[T any](t *testing.T, raw string) error {
	t.Helper()
	return json.Unmarshal([]byte(raw), new(T))
}

// TestUnmarshalFoldedNamesTakeThePlainDecodersVerdict: where member names are equal under case
// folding the engine stops as "ambiguous" once the numeric leaves are repaired, and the v1
// decoder's reading decides: the first bad VALUE is reported, the LAST value wins. Both leaves
// of the folded group are repaired and nothing is reported.
func TestUnmarshalFoldedNamesTakeThePlainDecodersVerdict(t *testing.T) {
	for _, tc := range []struct {
		raw  string
		want int64
	}{
		{`{"AB":1.5,"AB":7}`, 7},
		{`{"ab":0.5e1,"AB":-9223372036854775808,"aB":1.5}`, -9223372036854775808},
	} {
		var got struct {
			Ab int64 `json:"ab"`
		}
		if err := Unmarshal([]byte(tc.raw), &got); err != nil || got.Ab != tc.want {
			t.Errorf("%s: err=%v ab=%d, want nil and %d", tc.raw, err, got.Ab, tc.want)
		}
	}
	// The `,string` counterpart: the first of two repeated names is the bad one.
	var q struct {
		I int64 `json:"i,string"`
	}
	if err := Unmarshal([]byte(`{"i":"1\u002e5","i":"2"}`), &q); err != nil || q.I != 2 {
		t.Errorf("err=%v i=%d, want nil and 2", err, q.I)
	}
}

// TestUnmarshalFoldedNamesKeepTheUnsolvedProblem: when the plain decoder's verdict after the
// repair is a kind mismatch, that is the error returned, spelled exactly as json.Unmarshal spells
// it for the document the repair produced. The engine's own stop, the array behind the folded
// name, is never the one reported in its place.
func TestUnmarshalFoldedNamesKeepTheUnsolvedProblem(t *testing.T) {
	type folded struct {
		Ab int64 `json:"aB"`
	}
	raw := `{"AB":1.5,"aB":[{}],"aB":7}`
	var got folded
	err := Unmarshal([]byte(raw), &got)
	// The reference: what the plain decoder says about the document with the repairable leaf
	// repaired, which is the one problem still unsolved.
	want := plainVerdict[folded](t, `{"AB":null,"aB":[{}],"aB":7}`)
	if want == nil || errText(err) != errText(want) {
		t.Errorf("err = %v, want the plain decoder's %v", err, want)
	}
	// And the `,string` form: the second problem is reported by its own name.
	type quoted struct {
		I int64 `json:"i,string"`
		K int64 `json:"k"`
	}
	var g2 quoted
	err = Unmarshal([]byte(`{"i":"1\u002e5","k":[{}],"k":7}`), &g2)
	want = plainVerdict[quoted](t, `{"i":"1","k":[{}],"k":7}`)
	if want == nil || errText(err) != errText(want) {
		t.Errorf("err = %v, want the plain decoder's %v", err, want)
	}
}

// TestUnmarshalQuotedNumberWithEscapesIsSpliced: "5\u0030e4" spells 50e4. The engine reports the
// decoded text, which is not what the document holds at that offset; the splice compares the
// decoded text and replaces the token's own bytes. The healthy sibling is untouched.
func TestUnmarshalQuotedNumberWithEscapesIsSpliced(t *testing.T) {
	type doc struct {
		K *int64 `json:"k"`
		P *int64 `json:"p,string"`
	}
	for _, tc := range []struct {
		raw      string
		want     int64
		notWhole bool
	}{
		{`{"k":7,"p":"5\u0030e4"}`, 500000, false},
		{`{"k":7,"p":"1\u002e5"}`, 0, true}, // not whole: null, so the field stays nil
	} {
		var got doc
		if err := Unmarshal([]byte(tc.raw), &got); err != nil {
			t.Fatalf("Unmarshal(%s): %v", tc.raw, err)
		}
		if got.K == nil || *got.K != 7 || (got.P == nil) != tc.notWhole || (!tc.notWhole && *got.P != tc.want) {
			t.Errorf("%s: got K=%v P=%v, want K=7 and P=%d (nil: %v)", tc.raw, derefI64(got.K), got.P, tc.want, tc.notWhole)
		}
	}
}

// derefI64 spells an optional int64 for a message.
func derefI64(p *int64) any {
	if p == nil {
		return nil
	}
	return *p
}

// TestUnmarshalDoesNotAccumulate: every trial decode goes into a fresh value and the final decode
// starts from an empty destination, so a destination that is not idempotent under a repeated
// decode does not accumulate what a failed attempt leaves behind.
func TestUnmarshalDoesNotAccumulate(t *testing.T) {
	// A map keyed by NaN: every decode inserts the entry anew, because the key compares unequal
	// to itself.
	type nanDoc struct {
		M map[float64]int64 `json:"m"`
		N int64             `json:"n"`
	}
	for _, tc := range []struct {
		raw  string
		want int
	}{
		{`{"m":{"NaN":256.5},"n":1.5}`, 1},
		{`{"m":{"NaN":256.5},"m":{"NaN":256.5},"n":1.5}`, 2}, // as many as the document holds
	} {
		var got nanDoc
		if err := Unmarshal([]byte(tc.raw), &got); err != nil || len(got.M) != tc.want || got.N != 0 {
			t.Errorf("%s: err=%v len(m)=%d n=%d, want %d entries and n=0", tc.raw, err, len(got.M), got.N, tc.want)
		}
	}
	// An UnmarshalJSON that appends: one item per decode would give two.
	type apDoc struct {
		L *appending `json:"l"`
		N int64      `json:"n"`
	}
	var a apDoc
	if err := Unmarshal([]byte(`{"l":["a"],"n":1.5}`), &a); err != nil || a.L == nil || !reflect.DeepEqual(a.L.items, []string{"a"}) || a.N != 0 {
		t.Errorf("err=%v l=%+v n=%d, want one item and n=0", err, a.L, a.N)
	}
	// Repeated members are decoded as the plain decoder decodes them: both reach the method, so
	// its receiver holds both, exactly as with json.Unmarshal.
	var b apDoc
	if err := Unmarshal([]byte(`{"l":["a"],"l":["b"],"n":1.5}`), &b); err != nil || b.L == nil || !reflect.DeepEqual(b.L.items, []string{"a", "b"}) {
		t.Errorf("err=%v l=%+v, want [a b]", err, b.L)
	}
}

// TestUnmarshalPrefilledDestinationDoesNotAccumulate: the destination is emptied before the final
// decode, so what v held before the call is not merged into the result when a repair was needed.
func TestUnmarshalPrefilledDestinationDoesNotAccumulate(t *testing.T) {
	type doc struct {
		M map[float64]int64 `json:"m"`
		N int64             `json:"n"`
	}
	got := doc{M: map[float64]int64{1: 1}, N: 9}
	if err := Unmarshal([]byte(`{"m":{"NaN":256.5},"n":1.5}`), &got); err != nil || len(got.M) != 1 || got.N != 0 {
		t.Errorf("err=%v len(m)=%d n=%d, want one entry (the document's) and n=0", err, len(got.M), got.N)
	}
	// With no repair needed the destination is json.Unmarshal's to merge into, as always: the
	// document's value replaces the prefilled entry of the same key and n is overwritten.
	kept := doc{M: map[float64]int64{1: 1, 2: 2}, N: 9}
	if err := Unmarshal([]byte(`{"m":{"1":5},"n":3}`), &kept); err != nil || len(kept.M) != 2 || kept.M[1] != 5 || kept.M[2] != 2 || kept.N != 3 {
		t.Errorf("err=%v m=%v n=%d, want json.Unmarshal's merge (1→5, 2 kept) and n=3", err, kept.M, kept.N)
	}
}

// TestUnmarshalLeafBehindForwardingUnmarshaler: a numeric leaf behind a member with its own
// UnmarshalJSON is repaired although the engine cannot drive: the method returns the decoder's
// error with a path relative to its own bytes, and the engine annotates the member's position.
func TestUnmarshalLeafBehindForwardingUnmarshaler(t *testing.T) {
	type wrap struct {
		C *forwarding `json:"c"`
		N int64       `json:"n"`
	}
	for _, tc := range []struct {
		raw     string
		x, y, n int64
	}{
		{`{"c":{"x":1.5,"y":2},"n":3}`, 0, 2, 3},
		// A second leaf behind the same method: the plain decoder reports it with the very same
		// text and offset, because its offsets are the member's own; the engine tells them apart.
		{`{"c":{"x":1.5,"y":1.5},"n":3}`, 0, 0, 3},
		// A leaf at the root behind the method: both are repaired.
		{`{"c":{"x":1.5,"y":2},"n":3.5}`, 0, 2, 0},
		// A repeated member: the method runs for both, the last value wins.
		{`{"c":{"x":1.5,"y":2},"c":{"x":1.5,"y":9},"n":3}`, 0, 9, 3},
		// Two such members: each one's leaf is repaired.
		{`{"c":{"x":1.5},"d":{"x":1.5},"n":3}`, 0, 0, 3},
	} {
		var got wrap
		if err := Unmarshal([]byte(tc.raw), &got); err != nil || got.C == nil || got.C.X != tc.x || got.C.Y != tc.y || got.N != tc.n {
			t.Errorf("%s: err=%v c=%+v n=%d, want x=%d y=%d n=%d", tc.raw, err, got.C, got.N, tc.x, tc.y, tc.n)
		}
	}
	// The order of the members does not decide which leaf is repaired.
	type two struct {
		C *forwarding `json:"c"`
		D *forwarding `json:"d"`
		N int64       `json:"n"`
	}
	var got two
	if err := Unmarshal([]byte(`{"d":{"x":1.5,"y":1.5},"n":3}`), &got); err != nil || got.C != nil || got.D == nil || got.D.X != 0 || got.D.Y != 0 || got.N != 3 {
		t.Errorf("err=%v c=%+v d=%+v n=%d, want d.x and d.y null and n=3", err, got.C, got.D, got.N)
	}
}

// TestUnmarshalBehindForwardingUnmarshalerKeepsErrors: behind such a method a wrong KIND and an
// object KEY the destination cannot take stay errors, returned exactly as json.Unmarshal reports
// them; only representability failures of numeric leaves are tolerated.
func TestUnmarshalBehindForwardingUnmarshalerKeepsErrors(t *testing.T) {
	type wrap struct {
		C *forwarding `json:"c"`
		N int64       `json:"n"`
	}
	for _, raw := range []string{`{"c":{"x":"lots"}}`, `{"c":{"x":"5"},"n":3}`} {
		var got, plain wrap
		err := Unmarshal([]byte(raw), &got)
		want := json.Unmarshal([]byte(raw), &plain)
		if want == nil || errText(err) != errText(want) {
			t.Errorf("%s: err = %v, want the plain decoder's %v", raw, err, want)
		}
	}
	// A map key behind a member that is a plain struct: no walk may touch the key.
	type outer struct {
		C struct {
			K map[int64]int64 `json:"k"`
		} `json:"c"`
		N int64 `json:"n"`
	}
	for _, raw := range []string{`{"c":{"k":"lots"},"n":1.5}`, `{"c":{"k":{"lots":1}},"n":1.5}`} {
		var got, plain outer
		err := Unmarshal([]byte(raw), &got)
		want := json.Unmarshal([]byte(raw), &plain)
		if want == nil || errText(err) != errText(want) {
			t.Errorf("%s: err = %v, want the plain decoder's %v", raw, err, want)
		}
	}
}

// TestRepairWorkDoesNotFollowThePasses pins the cost of the repair in the repairer's own units,
// not on the clock: the engine has no resume position, so every bad leaf costs one more engine
// pass that reads the document from byte 0 up to that leaf again, and the charged work follows
// that. Two things are pinned so that the counter cannot be fooled on its own: the number of
// engine passes, counted where the engine is called, is one per bad leaf (plus the one that
// finds the document clean, when the pass bound leaves room for it), and the work is at least
// half a document per pass (no shape here has its bad leaves all in the first half) and at most
// one whole document per leaf plus four for the road: the clean pass and the plain decode (three
// per byte). The first version of the repair read the whole document for every bad leaf and
// charged one read for all the passes together, which let a 2 MB payload with 64 bad leaves
// decode 64 times on a budget meant for one.
func TestRepairWorkDoesNotFollowThePasses(t *testing.T) {
	// A document of pad bytes with bad leaves spread evenly over it, and the same with every bad
	// leaf at the very end: in the first the k-th pass reads about k/bad of the document, in the
	// second every pass reads nearly all of it. Both cost one pass per leaf.
	type doc struct {
		F string           `json:"f"`
		K map[string]int64 `json:"k"`
	}
	even := func(pad, bad int) []byte {
		var b strings.Builder
		b.WriteString(`{"k":{`)
		chunk := pad / bad
		for i := 0; i < bad; i++ {
			if i > 0 {
				b.WriteString(",")
			}
			fmt.Fprintf(&b, `"k%04d":%d.5`, i, i)
			b.WriteString(strings.Repeat(" ", chunk))
		}
		b.WriteString(`}}`)
		return []byte(b.String())
	}
	tail := func(pad, bad int) []byte {
		var b strings.Builder
		b.WriteString(`{"f":"`)
		b.WriteString(strings.Repeat("x", pad))
		b.WriteString(`","k":{`)
		for i := 0; i < bad; i++ {
			if i > 0 {
				b.WriteString(",")
			}
			fmt.Fprintf(&b, `"k%04d":%d.5`, i, i)
		}
		b.WriteString(`}}`)
		return []byte(b.String())
	}
	for _, shape := range []struct {
		name  string
		build func(pad, bad int) []byte
	}{{"evenly spread", even}, {"all at the end", tail}} {
		for _, tc := range []struct{ pad, bad int }{
			{64 << 10, 1},
			{64 << 10, 16},
			{256 << 10, 31},
			{256 << 10, 64},
			{2 << 20, 64},
		} {
			raw := shape.build(tc.pad, tc.bad)
			r := newRepairer(reflect.TypeFor[doc]())
			r.correct(raw)
			if r.unsolved != nil || r.edits != tc.bad {
				t.Errorf("%s, %d bad leaves: repaired %d, unsolved %v", shape.name, tc.bad, r.edits, r.unsolved)
				continue
			}
			// One engine pass per bad leaf, and one more over the repaired document that finds it
			// clean; at the pass bound the loop stops before that last pass.
			wantPasses := min(tc.bad+1, maxPasses)
			if r.passes != wantPasses {
				t.Errorf("%s, %d bad leaves: %d engine passes, want %d", shape.name, tc.bad, r.passes, wantPasses)
			}
			// The work must follow those passes: a pass that reads less than half the document on
			// average would mean the leaves lie in the first half while they are spread over all of
			// it, which no shape here does. Evenly spread the passes read (bad+1)/2 documents plus
			// the last one; all at the end, bad + 1 of them; the plain decode adds three either way.
			n := int64(len(raw))
			if floor := int64(r.passes) * n / 2; r.work < floor {
				t.Errorf("%s, %d bad leaves, %d bytes: work %d in %d passes, want at least %d", shape.name, tc.bad, n, r.work, r.passes, floor)
			}
			// And no more than what the passes account for: one whole document per pass at the most
			// (bad of them), the clean pass (one) and the plain decode (3 x len): (bad + 4) x len.
			if limit := (int64(tc.bad) + 4) * n; r.work > limit {
				t.Errorf("%s, %d bad leaves, %d bytes: work %d, want at most %d", shape.name, tc.bad, n, r.work, limit)
			}
		}
	}
}

// BenchmarkRepairTailPrefix shows the cost of the engine path as it is charged and as it is
// timed: one document of about 2 MiB with the bad leaves at its very end, so every engine pass
// reads the whole prefix, with 1, 16 and 64 bad leaves. work/len is the repairer's own reading of
// the cost, passes the number of engine passes; both must grow with the leaves, since the engine
// decodes from byte 0 again after every repair (the alternative, charging one read for all the
// passes, is the bug this benchmark makes visible).
func BenchmarkRepairTailPrefix(b *testing.B) {
	type doc struct {
		F string           `json:"f"`
		K map[string]int64 `json:"k"`
	}
	for _, bad := range []int{1, 16, 64} {
		var sb strings.Builder
		sb.WriteString(`{"f":"`)
		sb.WriteString(strings.Repeat("x", 2<<20))
		sb.WriteString(`","k":{`)
		for i := 0; i < bad; i++ {
			if i > 0 {
				sb.WriteString(",")
			}
			fmt.Fprintf(&sb, `"k%04d":%d.5`, i, i)
		}
		sb.WriteString(`}}`)
		raw := []byte(sb.String())
		b.Run(fmt.Sprintf("bad=%d", bad), func(b *testing.B) {
			var r *repairer
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				r = newRepairer(reflect.TypeFor[doc]())
				r.correct(raw)
				if r.unsolved != nil || r.edits != bad {
					b.Fatalf("repaired %d of %d, unsolved %v", r.edits, bad, r.unsolved)
				}
			}
			b.ReportMetric(float64(r.work)/float64(len(raw)), "work/len")
			b.ReportMetric(float64(r.passes), "passes")
		})
	}
}

// TestRepairWorkIsBounded pins the other side of the budget: a document that cannot be repaired,
// and one whose repair is cut off, costs no more than the budget allows, and the error returned
// is the decoder's own.
func TestRepairWorkIsBounded(t *testing.T) {
	type doc struct {
		K map[string]*int64 `json:"k"`
	}
	// More bad leaves than maxPasses: the pass bound stops the repair, not the budget, and the
	// error names the leaf that is still unsolved.
	var b strings.Builder
	b.WriteString(`{"k":{`)
	for i := 0; i < maxPasses+40; i++ {
		if i > 0 {
			b.WriteString(",")
		}
		fmt.Fprintf(&b, `"k%03d":1.5`, i)
	}
	b.WriteString(`}}`)
	var v doc
	err := Unmarshal([]byte(b.String()), &v)
	if err == nil || !strings.Contains(err.Error(), fmt.Sprintf("k%03d", maxPasses)) {
		t.Errorf("err = %v, want the leaf past the bound reported", err)
	}
	// A repair that needs the walk (the engine cannot drive) is bounded by the same budget.
	r := newRepairer(reflect.TypeFor[doc]())
	r.correct([]byte(b.String()))
	if r.work > maxRepairWork {
		t.Errorf("work %d exceeds the budget %d", r.work, maxRepairWork)
	}
	if r.edits > maxPasses {
		t.Errorf("%d edits, want at most %d", r.edits, maxPasses)
	}
}

// TestParseExactDecimalStopsAccumulatingTheExponent pins the guard of the exponent loop: it stops
// adding digits once the exponent is clearly beyond maxExponent, so a long exponent neither
// overflows the int nor wraps around into a small one. Leading zeros of an exponent change
// nothing, as they should not: what matters is that no exponent DIGITS wrap the int.
func TestParseExactDecimalStopsAccumulatingTheExponent(t *testing.T) {
	for _, tc := range []struct {
		literal string
		ok      bool
		exp     int
	}{
		{"1e400", true, 400},   // just inside
		{"1e401", false, 0},    // just outside
		{"1e-400", true, -400}, // just inside, negative
		{"1e-401", false, 0},   // just outside, negative
		// The exponent is counted on the value, not on the digits: 1.5e401 is 15e400.
		{"1.5e401", true, 400},
		// A 20-digit exponent is beyond the bound, whatever its digits: without the guard the
		// accumulation would wrap the int and a wrapped small value would be taken for the real one.
		{"1e" + strings.Repeat("9", 20), false, 0},
		{"1e" + strings.Repeat("1", 20), false, 0},
		{"1e-" + strings.Repeat("9", 20), false, 0},
		// Leading zeros spell a small exponent and are one: 1e000...0 is 1 and 1e000...01 is 10.
		{"1e" + strings.Repeat("0", 20), true, 0},
		{"1e+" + strings.Repeat("0", 19) + "1", true, 1},
		{"1.000e2", true, -1}, // 1000e-1 = 100: a whole number
	} {
		d, ok := parseExactDecimal(tc.literal)
		if ok != tc.ok {
			t.Errorf("parseExactDecimal(%s) ok = %v, want %v", tc.literal, ok, tc.ok)
			continue
		}
		if ok && d.exp != tc.exp {
			t.Errorf("parseExactDecimal(%s) exp = %d, want %d", tc.literal, d.exp, tc.exp)
		}
	}
	// What the accepted ones mean: a whole number that fits is kept as that number.
	for literal, want := range map[string]string{
		"1e0":                                 "1",
		"1.000e0":                             "1",
		"100e-2":                              "1",
		"1e" + strings.Repeat("0", 20):        "1",
		"1e+" + strings.Repeat("0", 19) + "1": "10",
		"1.000e2":                             "100",
	} {
		d, ok := parseExactDecimal(literal)
		if !ok {
			t.Errorf("parseExactDecimal(%s) refused", literal)
			continue
		}
		if got := d.integral(); got != want {
			t.Errorf("%s integral = %q, want %q", literal, got, want)
		}
	}
	// And through Unmarshal: the leading zeros end in a field, as the number they spell.
	var v struct {
		A *int64 `json:"a"`
		B *int64 `json:"b"`
	}
	raw := `{"a":1e` + strings.Repeat("0", 20) + `,"b":1e+` + strings.Repeat("0", 19) + `1}`
	if err := Unmarshal([]byte(raw), &v); err != nil || v.A == nil || *v.A != 1 || v.B == nil || *v.B != 10 {
		t.Errorf("err=%v a=%v b=%v, want 1 and 10", err, v.A, v.B)
	}
}
