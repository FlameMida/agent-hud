package hostjson

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"reflect"
	"slices"
	"strings"
	"testing"

	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
)

type target struct {
	Model struct {
		DisplayName string `json:"display_name"`
	} `json:"model"`
	Ctx struct {
		Size    int64    `json:"context_window_size"`
		UsedPct *float64 `json:"used_percentage"`
		Cost    *float64 `json:"total_cost_usd"`
		Nested  struct {
			Count *int `json:"count"`
		} `json:"nested"`
		Tokens []int64 `json:"tokens"`
	} `json:"context_window"`
}

func TestUnmarshalHappyPathUnchanged(t *testing.T) {
	var v target
	err := Unmarshal([]byte(`{"model":{"display_name":"Grok 4.20"},"context_window":{"context_window_size":256000,"used_percentage":12.5,"total_cost_usd":0.4213,"nested":{"count":3},"tokens":[1,2,3]}}`), &v)
	if err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	if v.Model.DisplayName != "Grok 4.20" || v.Ctx.Size != 256000 || v.Ctx.UsedPct == nil || *v.Ctx.UsedPct != 12.5 || v.Ctx.Nested.Count == nil || *v.Ctx.Nested.Count != 3 || len(v.Ctx.Tokens) != 3 {
		t.Fatalf("decoded = %+v", v)
	}
}

// TestUnmarshalFloatWhereIntExpected: only the offending field is dropped; everything else renders.
func TestUnmarshalFloatWhereIntExpected(t *testing.T) {
	var v target
	err := Unmarshal([]byte(`{"model":{"display_name":"Grok 4.20"},"context_window":{"context_window_size":256000,"nested":{"count":3.5},"tokens":[1,2,3]}}`), &v)
	if err != nil {
		t.Fatalf("Unmarshal must tolerate a float in an int field, got %v", err)
	}
	if v.Model.DisplayName != "Grok 4.20" || v.Ctx.Size != 256000 {
		t.Fatalf("unrelated fields lost: %+v", v)
	}
	if v.Ctx.Nested.Count != nil {
		t.Fatalf("bad count should be nil, got %v", *v.Ctx.Nested.Count)
	}
	if len(v.Ctx.Tokens) != 3 {
		t.Fatalf("tokens lost: %v", v.Ctx.Tokens)
	}
}

// TestUnmarshalOverflowingNumber: 1e400 overflows float64; the rest of the payload still decodes.
func TestUnmarshalOverflowingNumber(t *testing.T) {
	var v target
	err := Unmarshal([]byte(`{"model":{"display_name":"K2"},"context_window":{"context_window_size":256000,"total_cost_usd":1e400,"used_percentage":7}}`), &v)
	if err != nil {
		t.Fatalf("Unmarshal must tolerate an overflowing number, got %v", err)
	}
	if v.Model.DisplayName != "K2" || v.Ctx.Size != 256000 || v.Ctx.UsedPct == nil || *v.Ctx.UsedPct != 7 {
		t.Fatalf("unrelated fields lost: %+v", v)
	}
	if v.Ctx.Cost != nil {
		t.Fatalf("overflowing cost should be nil, got %v (Inf=%v)", *v.Ctx.Cost, math.IsInf(*v.Ctx.Cost, 0))
	}
}

// TestUnmarshalIntOverflow: a huge integer in an int64 field is dropped, not fatal.
func TestUnmarshalIntOverflow(t *testing.T) {
	var v target
	err := Unmarshal([]byte(`{"model":{"display_name":"K2"},"context_window":{"context_window_size":99999999999999999999999,"tokens":[1,2]}}`), &v)
	if err != nil {
		t.Fatalf("Unmarshal must tolerate an int64 overflow, got %v", err)
	}
	if v.Model.DisplayName != "K2" || len(v.Ctx.Tokens) != 2 {
		t.Fatalf("unrelated fields lost: %+v", v)
	}
	if v.Ctx.Size != 0 {
		t.Fatalf("overflowing size should be 0, got %d", v.Ctx.Size)
	}
}

// TestUnmarshalBadElementInArray: one bad array element is nulled; siblings survive.
func TestUnmarshalBadElementInArray(t *testing.T) {
	var v target
	err := Unmarshal([]byte(`{"model":{"display_name":"K2"},"context_window":{"tokens":[1,2.5,3]}}`), &v)
	if err != nil {
		t.Fatalf("Unmarshal must tolerate a bad array element, got %v", err)
	}
	if len(v.Ctx.Tokens) != 3 || v.Ctx.Tokens[0] != 1 || v.Ctx.Tokens[2] != 3 {
		t.Fatalf("array siblings lost: %v", v.Ctx.Tokens)
	}
}

// TestUnmarshalStrictOnSyntaxAndShape: real contract breaks still fail loudly.
func TestUnmarshalStrictOnSyntaxAndShape(t *testing.T) {
	cases := map[string]string{
		"syntax":     `{"model":`,
		"not-object": `[]`,
		"wrong-type": `{"model":"a string"}`,
		"string-num": `{"context_window":{"used_percentage":"lots"}}`,
		"trailing":   `{"model":{}} {"extra":1}`,
	}
	for name, raw := range cases {
		t.Run(name, func(t *testing.T) {
			var v target
			if err := Unmarshal([]byte(raw), &v); err == nil {
				t.Fatalf("Unmarshal(%q) err = nil, want failure", raw)
			}
		})
	}
}

// TestUnmarshalNullsAndEmpty remain plain nulls/zero values, never errors.
func TestUnmarshalNullsAndEmpty(t *testing.T) {
	var v target
	if err := Unmarshal([]byte(`{"context_window":{"used_percentage":null,"total_cost_usd":null,"tokens":null}}`), &v); err != nil {
		t.Fatalf("nulls must decode: %v", err)
	}
	if v.Ctx.UsedPct != nil || v.Ctx.Cost != nil || v.Ctx.Tokens != nil {
		t.Fatalf("nulls mishandled: %+v", v)
	}
	var empty target
	if err := Unmarshal([]byte(`{}`), &empty); err != nil {
		t.Fatalf("empty object must decode: %v", err)
	}
}

// TestUnmarshalIsPure ensures the helper never mutates its input.
func TestUnmarshalIsPure(t *testing.T) {
	raw := []byte(`{"context_window":{"total_cost_usd":1e400,"nested":{"count":3}}}`)
	orig := append([]byte(nil), raw...)
	var v target
	if err := Unmarshal(raw, &v); err != nil {
		t.Fatal(err)
	}
	if string(raw) != string(orig) {
		t.Fatalf("input mutated")
	}
}

// counting counts how often UnmarshalJSON runs on ONE receiver, told apart by its address: the
// repair decodes trial documents into fresh values, and only the caller's own value counts.
type counting struct {
	N int64
}

var countingCalls = map[*counting]int{}

func (c *counting) UnmarshalJSON(b []byte) error {
	countingCalls[c]++
	var p struct {
		N int64 `json:"n"`
	}
	if err := json.Unmarshal(b, &p); err != nil {
		return err
	}
	c.N = p.N
	return nil
}

// TestUnmarshalWritesVDirectlyAtMostTwice pins the promise about the caller's value: it is decoded
// into by the first attempt and, when a repair succeeds, once more with the corrected document,
// whatever the number of passes. A method on v that counts its calls per receiver sees exactly two
// on the caller's value.
func TestUnmarshalWritesVDirectlyAtMostTwice(t *testing.T) {
	type doc struct {
		Custom counting `json:"custom"`
		Bad    []int64  `json:"bad"`
	}
	// Many bad leaves, so that the repair needs many passes: the count must not follow them.
	var bad strings.Builder
	for i := 0; i < 20; i++ {
		if i > 0 {
			bad.WriteString(",")
		}
		fmt.Fprintf(&bad, "%d.5", i)
	}
	raw := []byte(`{"custom":{"n":7},"bad":[` + bad.String() + `]}`)
	var v doc
	countingCalls = map[*counting]int{}
	if err := Unmarshal(raw, &v); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	if got := countingCalls[&v.Custom]; got != 2 {
		t.Fatalf("UnmarshalJSON of the caller's value ran %d times, want 2: the attempt and the final decode", got)
	}
	if v.Custom.N != 7 || len(v.Bad) != 20 {
		t.Fatalf("decoded = custom %d, %d bad elements; want 7 and 20", v.Custom.N, len(v.Bad))
	}
	for i, n := range v.Bad {
		if n != 0 {
			t.Fatalf("bad[%d] = %d, want 0 (null)", i, n)
		}
	}
	// When the first attempt succeeds the count is one; the repair never runs.
	countingCalls = map[*counting]int{}
	if err := Unmarshal([]byte(`{"custom":{"n":1}}`), &v); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	if got := countingCalls[&v.Custom]; got != 1 {
		t.Fatalf("UnmarshalJSON ran %d times for a valid document, want 1", got)
	}
	// When nothing can be done the count is one as well: the failed attempt, and v is left as the
	// plain decoder leaves it.
	countingCalls = map[*counting]int{}
	var v2 doc
	if err := Unmarshal([]byte(`{"custom":{"n":"lots"}}`), &v2); err == nil {
		t.Fatal("Unmarshal accepted a string for custom.n")
	}
	if got := countingCalls[&v2.Custom]; got != 1 {
		t.Fatalf("UnmarshalJSON ran %d times for an unsolvable document, want 1", got)
	}
}

// kimiPayload mirrors the camelCase shape the Kimi host sends.
type kimiPayload struct {
	Model            string  `json:"model"`
	ContextUsage     float64 `json:"contextUsage"`
	ContextTokens    int64   `json:"contextTokens"`
	MaxContextTokens int64   `json:"maxContextTokens"`
	SessionID        string  `json:"sessionId"`
}

// TestUnmarshalTwoBadScalarsRecover: a payload with two unrepresentable numbers used to fail
// outright, naming a field that had already been repaired. Every offending leaf is fixed and the
// rest of the payload survives.
func TestUnmarshalTwoBadScalarsRecover(t *testing.T) {
	var v kimiPayload
	raw := `{"model":"kimi-k2","contextUsage":0.25,"contextTokens":50000.5,"maxContextTokens":200000.7,"sessionId":"s1"}`
	if err := Unmarshal([]byte(raw), &v); err != nil {
		t.Fatalf("Unmarshal must repair both bad scalars, got %v", err)
	}
	if v.Model != "kimi-k2" || v.SessionID != "s1" || v.ContextUsage != 0.25 {
		t.Fatalf("healthy fields lost: %+v", v)
	}
	if v.ContextTokens != 0 || v.MaxContextTokens != 0 {
		t.Fatalf("non-integral values should be null, got %+v", v)
	}
}

// TestUnmarshalArrayWithTwoBadElements: an array with more than one bad element is repaired.
func TestUnmarshalArrayWithTwoBadElements(t *testing.T) {
	var v target
	raw := `{"context_window":{"tokens":[1,2.5,3,4.5,5]}}`
	if err := Unmarshal([]byte(raw), &v); err != nil {
		t.Fatalf("Unmarshal must repair both bad elements, got %v", err)
	}
	want := []int64{1, 0, 3, 0, 5}
	if len(v.Ctx.Tokens) != len(want) {
		t.Fatalf("tokens = %v, want %v", v.Ctx.Tokens, want)
	}
	for i := range want {
		if v.Ctx.Tokens[i] != want[i] {
			t.Fatalf("tokens = %v, want %v", v.Ctx.Tokens, want)
		}
	}
}

// TestUnmarshalIntegralFloatKept: a float literal that denotes a whole number is kept when it
// fits the integer field, in every spelling.
func TestUnmarshalIntegralFloatKept(t *testing.T) {
	cases := map[string]int64{
		`{"contextTokens":50000.0}`: 50000,
		`{"contextTokens":5e4}`:     50000,
		`{"contextTokens":5E4}`:     50000,
		`{"contextTokens":5.0e+4}`:  50000,
		`{"contextTokens":1.50e2}`:  150,
		`{"contextTokens":100e-2}`:  1,
		`{"contextTokens":-3.0}`:    -3,
		`{"contextTokens":0.0}`:     0,
		`{"contextTokens":0.5e1}`:   5,
	}
	for raw, want := range cases {
		var v struct {
			ContextTokens int64 `json:"contextTokens"`
			Optional      *int  `json:"optional"`
		}
		if err := Unmarshal([]byte(raw), &v); err != nil {
			t.Fatalf("Unmarshal(%s): %v", raw, err)
		}
		if v.ContextTokens != want {
			t.Fatalf("Unmarshal(%s) contextTokens = %d, want %d", raw, v.ContextTokens, want)
		}
	}
	// A whole number is also kept through a pointer leaf and when the low digits exceed float64
	// precision, which is why the literal is parsed exactly rather than through a float.
	var v struct {
		Optional *int  `json:"optional"`
		Big      int64 `json:"big"`
	}
	if err := Unmarshal([]byte(`{"optional":5e4,"big":9007199254740993.0}`), &v); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	if v.Optional == nil || *v.Optional != 50000 {
		t.Fatalf("optional = %v, want 50000", v.Optional)
	}
	if v.Big != 9007199254740993 {
		t.Fatalf("big = %d, want 9007199254740993", v.Big)
	}
}

// TestUnmarshalOverflowNulled: a literal that overflows its type becomes null, never Inf.
func TestUnmarshalOverflowNulled(t *testing.T) {
	var v struct {
		Cost  float64 `json:"cost"`
		Small float32 `json:"small"`
	}
	if err := Unmarshal([]byte(`{"cost":1e400,"small":1e39}`), &v); err != nil {
		t.Fatalf("Unmarshal must null overflowing numbers, got %v", err)
	}
	if v.Cost != 0 || math.IsInf(v.Cost, 0) || math.IsInf(float64(v.Small), 0) {
		t.Fatalf("overflowing numbers must decode to zero, got %+v", v)
	}
	// An *float64 leaf becomes a nil pointer, the same as a JSON null would.
	var p struct {
		Cost *float64 `json:"cost"`
	}
	if err := Unmarshal([]byte(`{"cost":1e400}`), &p); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	if p.Cost != nil {
		t.Fatalf("overflowing cost should be nil, got %v", *p.Cost)
	}
}

// TestUnmarshalNonIntegralNulled: a fraction in an integer field is null; it is never truncated,
// not even when the fraction is too small for a float64 to see.
func TestUnmarshalNonIntegralNulled(t *testing.T) {
	for _, raw := range []string{`{"n":50000.5}`, `{"n":1e-400}`, `{"n":1.0000000000000000001}`} {
		var v struct {
			N int64 `json:"n"`
		}
		if err := Unmarshal([]byte(raw), &v); err != nil {
			t.Fatalf("Unmarshal(%s): %v", raw, err)
		}
		if v.N != 0 {
			t.Fatalf("Unmarshal(%s) n = %d, want 0", raw, v.N)
		}
	}
}

// TestUnmarshalOutOfRangeNulled: a whole number that does not fit the integer type is null.
func TestUnmarshalOutOfRangeNulled(t *testing.T) {
	type payload struct {
		I int64  `json:"i"`
		U uint64 `json:"u"`
		S int8   `json:"s"`
		B uint8  `json:"b"`
	}
	var v payload
	raw := `{"i":99999999999999999999999,"u":-1,"s":300,"b":256.0}`
	if err := Unmarshal([]byte(raw), &v); err != nil {
		t.Fatalf("Unmarshal must null out-of-range integers, got %v", err)
	}
	if v.I != 0 || v.U != 0 || v.S != 0 || v.B != 0 {
		t.Fatalf("out-of-range integers must decode to zero, got %+v", v)
	}
	// Boundary values that do fit are kept exactly.
	var edge payload
	if err := Unmarshal([]byte(`{"i":-9223372036854775808.0,"u":18446744073709551615e0,"s":-128.0,"b":255.0}`), &edge); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	if edge.I != -9223372036854775808 || edge.U != 18446744073709551615 || edge.S != -128 || edge.B != 255 {
		t.Fatalf("boundary values = %+v", edge)
	}
}

// TestUnmarshalNumberIntoNonNumericIsError: a number where the contract says string, bool,
// struct or slice is a contract break and is reported, never silently turned into null.
func TestUnmarshalNumberIntoNonNumericIsError(t *testing.T) {
	cases := map[string]struct {
		raw  string
		dest any
	}{
		"string": {`{"model":12345}`, &struct {
			Model string `json:"model"`
		}{}},
		"bool": {`{"planMode":1}`, &struct {
			PlanMode bool `json:"planMode"`
		}{}},
		"struct": {`{"model":7}`, &struct {
			Model struct {
				DisplayName string `json:"display_name"`
			} `json:"model"`
		}{}},
		"slice": {`{"tokens":5}`, &struct {
			Tokens []int64 `json:"tokens"`
		}{}},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			err := Unmarshal([]byte(c.raw), c.dest)
			if err == nil {
				t.Fatalf("Unmarshal(%s) err = nil, want a type error", c.raw)
			}
			var ute *json.UnmarshalTypeError
			if !errors.As(err, &ute) {
				t.Fatalf("Unmarshal(%s) err = %T %v, want *json.UnmarshalTypeError", c.raw, err, err)
			}
			if !strings.Contains(err.Error(), "cannot unmarshal number ") {
				t.Fatalf("Unmarshal(%s) err = %v, want the original type-mismatch error", c.raw, err)
			}
		})
	}
}

// suffixPayload is the shape that defeated suffix matching: a healthy top-level leaf whose path
// is a textual suffix of the bad nested leaf's path.
type suffixPayload struct {
	CW *struct {
		UsedPercentage *float64 `json:"used_percentage"`
	} `json:"cw"`
	UsedPercentage *float64 `json:"used_percentage"`
}

// TestUnmarshalSuffixPathKeepsHealthyLeaf: only the leaf that failed is neutralized. The healthy
// top-level used_percentage used to be nulled as well because its path is a suffix of
// "cw.used_percentage".
func TestUnmarshalSuffixPathKeepsHealthyLeaf(t *testing.T) {
	var v suffixPayload
	if err := Unmarshal([]byte(`{"cw":{"used_percentage":1e400},"used_percentage":9}`), &v); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	if v.CW == nil || v.CW.UsedPercentage != nil {
		t.Fatalf("overflowing nested used_percentage should be nil, got %+v", v.CW)
	}
	if v.UsedPercentage == nil || *v.UsedPercentage != 9 {
		t.Fatalf("healthy top-level used_percentage lost: %v", v.UsedPercentage)
	}
	// The same shape with the roles reversed: the bad leaf is the one whose path is the suffix.
	var w suffixPayload
	if err := Unmarshal([]byte(`{"cw":{"used_percentage":9},"used_percentage":1e400}`), &w); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	if w.UsedPercentage != nil {
		t.Fatalf("overflowing top-level used_percentage should be nil, got %v", *w.UsedPercentage)
	}
	if w.CW == nil || w.CW.UsedPercentage == nil || *w.CW.UsedPercentage != 9 {
		t.Fatalf("healthy nested used_percentage lost: %+v", w.CW)
	}
}

// TestUnmarshalDottedMapKeyExactPath: a map key containing a dot must not be mistaken for a
// nested path. Only the entry the decoder rejected is neutralized.
func TestUnmarshalDottedMapKeyExactPath(t *testing.T) {
	var v struct {
		Dotted map[string]int64 `json:"dotted"`
	}
	if err := Unmarshal([]byte(`{"dotted":{"a.b":1.5,"c":2}}`), &v); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	if len(v.Dotted) != 2 || v.Dotted["a.b"] != 0 || v.Dotted["c"] != 2 {
		t.Fatalf("dotted = %v, want map[a.b:0 c:2]", v.Dotted)
	}
	// The genuine nested reading of the same flattened path, as a map of maps.
	var w struct {
		Dotted map[string]map[string]int64 `json:"dotted"`
	}
	if err := Unmarshal([]byte(`{"dotted":{"a":{"b":1.5,"c":2}}}`), &w); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	if w.Dotted["a"]["b"] != 0 || w.Dotted["a"]["c"] != 2 {
		t.Fatalf("dotted = %v, want a.b null and a.c 2", w.Dotted)
	}
	// A key containing a slash is escaped in the flattened path ("a~1b"); it is still one key.
	var x struct {
		X map[string]int64 `json:"x"`
	}
	if err := Unmarshal([]byte(`{"x":{"a/b":1.5,"a~b":2,"c":3}}`), &x); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	if x.X["a/b"] != 0 || x.X["a~b"] != 2 || x.X["c"] != 3 {
		t.Fatalf("x = %v, want map[a/b:0 a~b:2 c:3]", x.X)
	}
}

// TestUnmarshalExactPath: the leaf is found by its exact path even when the flattened path has
// another reading in the same document.
func TestUnmarshalExactPath(t *testing.T) {
	var v struct {
		A struct {
			B int64 `json:"b"`
			C int64 `json:"c"`
		} `json:"a"`
		AB int64 `json:"a.b"`
	}
	// "a.b" names the nested leaf: the struct field tagged "a.b" is untouched, and so is a.c.
	if err := Unmarshal([]byte(`{"a":{"b":1.5,"c":3},"a.b":2}`), &v); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	if v.A.B != 0 || v.A.C != 3 || v.AB != 2 {
		t.Fatalf("got %+v, want A.B=0 A.C=3 AB=2", v)
	}
	// Case-insensitive name match: the decoder accepts "A" for the field tagged "a" and reports
	// the name as written.
	var w struct {
		A struct {
			B int64 `json:"b"`
		} `json:"a"`
		AB int64 `json:"a.b"`
	}
	if err := Unmarshal([]byte(`{"A":{"b":1.5},"a.b":2}`), &w); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	if w.A.B != 0 || w.AB != 2 {
		t.Fatalf("got %+v, want A.B=0 AB=2", w)
	}
}

// TestUnmarshalArrayElementsExact: only the failing element of an array of objects is touched.
func TestUnmarshalArrayElementsExact(t *testing.T) {
	var v struct {
		Items []struct {
			UsedPercentage *float64 `json:"used_percentage"`
			ID             int64    `json:"id"`
		} `json:"items"`
	}
	if err := Unmarshal([]byte(`{"items":[{"used_percentage":1e400,"id":1},{"used_percentage":5,"id":2}]}`), &v); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	if len(v.Items) != 2 || v.Items[0].ID != 1 || v.Items[1].ID != 2 {
		t.Fatalf("items lost: %+v", v.Items)
	}
	if v.Items[0].UsedPercentage != nil {
		t.Fatalf("items[0].used_percentage should be nil, got %v", *v.Items[0].UsedPercentage)
	}
	if v.Items[1].UsedPercentage == nil || *v.Items[1].UsedPercentage != 5 {
		t.Fatalf("items[1].used_percentage lost: %v", v.Items[1].UsedPercentage)
	}
	// A root array with several bad elements, at different depths.
	var m struct {
		Matrix [][]int64 `json:"matrix"`
	}
	if err := Unmarshal([]byte(`{"matrix":[[1,2.5],[3.5,4]]}`), &m); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	if len(m.Matrix) != 2 || len(m.Matrix[0]) != 2 || len(m.Matrix[1]) != 2 {
		t.Fatalf("matrix = %v", m.Matrix)
	}
	if m.Matrix[0][0] != 1 || m.Matrix[0][1] != 0 || m.Matrix[1][0] != 0 || m.Matrix[1][1] != 4 {
		t.Fatalf("matrix = %v, want [[1 0] [0 4]]", m.Matrix)
	}
}

// TestUnmarshalRootScalar: the offending value can be the whole document. One that is replaced by
// null then follows json.Unmarshal's null semantics: a non-pointer keeps its previous value, a
// pointer becomes nil.
func TestUnmarshalRootScalar(t *testing.T) {
	var n int64
	if err := Unmarshal([]byte(`2.5`), &n); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	if n != 0 {
		t.Fatalf("n = %d, want 0", n)
	}
	if err := Unmarshal([]byte(`5e4`), &n); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	if n != 50000 {
		t.Fatalf("n = %d, want 50000", n)
	}
	var p *int64
	if err := Unmarshal([]byte(`2.5`), &p); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	if p != nil {
		t.Fatalf("p = %v, want nil", *p)
	}
	var f float64
	if err := Unmarshal([]byte(`1e400`), &f); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	if f != 0 || math.IsInf(f, 0) {
		t.Fatalf("f = %v, want 0", f)
	}
	var tokens []int64
	if err := Unmarshal([]byte(`[1.5,2]`), &tokens); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	if len(tokens) != 2 || tokens[0] != 0 || tokens[1] != 2 {
		t.Fatalf("tokens = %v, want [0 2]", tokens)
	}
	// A root scalar of the wrong kind is still an error.
	if err := Unmarshal([]byte(`"x"`), &n); err == nil {
		t.Fatal(`Unmarshal("x" into int64) err = nil, want failure`)
	}
}

// locatedProblem decodes raw with the engine and returns the problem it reports, the way the
// repairer does, so that tests can drive spliceLeaf with a record the engine really produced.
func locatedProblem(t *testing.T, raw []byte, v any) (typeProblem, *jsonv2.SemanticError) {
	t.Helper()
	r := newRepairer(reflect.TypeOf(v).Elem())
	serr, _ := r.engineError(raw)
	problem, ok := engineProblem(raw, serr)
	if !ok || serr == nil {
		t.Fatalf("the engine must report a numeric leaf for %s, got %+v", raw, serr)
	}
	return problem, serr
}

// TestRepairSplicesOnlyTheOffendingLiteral: the repair replaces exactly the bytes of the rejected
// literal. Every other byte of the document stays as the host wrote it (whitespace, key order,
// repeated keys), which re-encoding a generic decode could not promise.
func TestRepairSplicesOnlyTheOffendingLiteral(t *testing.T) {
	cases := []struct{ raw, want string }{
		// A non-integral value becomes a bare null; neighbors are untouched.
		{`{ "a" : [ 2.5 , 7 ] , "b" : "<kimi>" }`, `{ "a" : [ null , 7 ] , "b" : "<kimi>" }`},
		// An integral one is rewritten as a plain integer at the very same position.
		{`{ "a" : [ 1.50e2 , 7 ] }`, `{ "a" : [ 150 , 7 ] }`},
		// A `,string` field only accepts a quoted number, so the replacement stays quoted.
		{`{ "s" : "5e4" }`, `{ "s" : "50000" }`},
	}
	for _, c := range cases {
		var v struct {
			A []int64 `json:"a"`
			B string  `json:"b"`
			S int64   `json:"s,string"`
		}
		problem, serr := locatedProblem(t, []byte(c.raw), &v)
		fixed, changed := spliceLeaf([]byte(c.raw), serr, problem)
		if !changed {
			t.Fatalf("spliceLeaf(%s) changed nothing", c.raw)
		}
		if string(fixed) != c.want {
			t.Fatalf("spliceLeaf(%s) = %s, want %s", c.raw, fixed, c.want)
		}
	}
}

// TestSpliceLeafRefusesKindMismatch: for a kind mismatch the engine reports the kind of the
// offending token but no literal, so a check that trusted the offset alone could cut bytes out
// of the document that are not a number. spliceLeaf must refuse anything that is not a number
// token whose bytes equal the reported literal.
func TestSpliceLeafRefusesKindMismatch(t *testing.T) {
	var v struct {
		Model string `json:"model"`
	}
	payload := []byte(`{"model":12345,"x":null}`)
	ute := mustTypeErr(t, payload, &v)
	// The problem is deliberately mislabeled as a tolerated one: that is exactly the state a
	// regression of classifyTypeError would produce, and the splice must still refuse.
	problem := typeProblem{ute: ute, literal: "null"}
	r := newRepairer(reflect.TypeOf(v))
	serr, _ := r.engineError(payload)
	if serr == nil {
		t.Fatal("the engine must report a position for a kind mismatch")
	}
	if serr.JSONKind != jsontext.KindNumber || len(serr.JSONValue) != 0 {
		t.Fatalf("engine reported kind %v value %q; this test no longer exercises the hazard", serr.JSONKind, serr.JSONValue)
	}
	if _, spliced := spliceLeaf(payload, serr, problem); spliced {
		t.Fatal("spliceLeaf spliced a kind mismatch")
	}
	// With the literal the token really holds, the engine's record still carries no value, so
	// there is nothing to verify the splice against: refuse rather than guess.
	if _, spliced := spliceLeaf(payload, serr, typeProblem{ute: ute, literal: "12345"}); spliced {
		t.Fatal("spliceLeaf spliced a kind mismatch on an unverified literal")
	}
	// With no literal and no value the two comparisons are vacuously true; the guard on their
	// length is what keeps the splice from inserting a replacement at the offset.
	if _, spliced := spliceLeaf(payload, serr, typeProblem{ute: ute, literal: ""}); spliced {
		t.Fatal("spliceLeaf spliced a record without a literal")
	}
}

// TestSpliceLeafRefusesWhatItCannotPin completes the test above for a record that is right for
// the document it was made from. The splice runs for that one, and refuses the same record with
// another literal, with no literal, or over a document in which the offset no longer sits on the
// literal, whether it is off by a byte or beyond the end.
func TestSpliceLeafRefusesWhatItCannotPin(t *testing.T) {
	var v struct {
		N *int64 `json:"n"`
		K *int64 `json:"k"`
	}
	raw := []byte(`{ "n" : 50000.0 , "k" : 7 }`)
	problem, serr := locatedProblem(t, raw, &v)
	if problem.literal != "50000.0" {
		t.Fatalf("the engine must report the literal 50000.0, got %+v", problem)
	}
	if serr.JSONKind != jsontext.KindNumber || string(serr.JSONValue) != "50000.0" {
		t.Fatalf("the engine must report the number token 50000.0, got kind %v value %q", serr.JSONKind, serr.JSONValue)
	}
	if fixed, spliced := spliceLeaf(raw, serr, problem); !spliced || string(fixed) != `{ "n" : 50000 , "k" : 7 }` {
		t.Fatalf("spliceLeaf = %s (spliced=%v), want the literal rewritten in place", fixed, spliced)
	}
	for _, tc := range []struct {
		label   string
		cur     []byte
		problem typeProblem
	}{
		{"another literal", raw, typeProblem{ute: problem.ute, literal: "50000.1"}},
		{"no literal", raw, typeProblem{ute: problem.ute, literal: ""}},
		// The same record over another document: the offset sits one byte off ...
		{"offset off by one", append([]byte(" "), raw...), problem},
		// ... or past the end of a shorter document.
		{"offset beyond the document", []byte(`{"n":50000.0}`), problem},
	} {
		if fixed, spliced := spliceLeaf(tc.cur, serr, tc.problem); spliced {
			t.Errorf("%s: spliceLeaf changed the document to %s", tc.label, fixed)
		}
	}
}

// TestObjectKeyAtReadsTheDocument: a key is a quoted string token followed by a colon. Records
// are fabricated here, the way no engine ever produces them, to check each part of that rule on
// its own: the kind, the quotes, a record that does not sit on the document's bytes, and a token
// that is followed by something other than a colon, however far away the next colon is.
func TestObjectKeyAtReadsTheDocument(t *testing.T) {
	raw := []byte(`{ "m" : { "lots" : "lots" } , "n" : "5e4" }`)
	key := int64(strings.Index(string(raw), `"lots"`))   // the member name
	val := key + int64(len(`"lots" : `))                 // the member's value
	quoted := int64(strings.Index(string(raw), `"5e4"`)) // the value of a `,string` field
	record := func(kind jsontext.Kind, offset int64, value string) *jsonv2.SemanticError {
		return &jsonv2.SemanticError{JSONKind: kind, ByteOffset: offset, JSONValue: jsontext.Value(value)}
	}
	yes := []struct {
		label string
		serr  *jsonv2.SemanticError
	}{
		{"a key", record(jsontext.KindString, key, `"lots"`)},
		{"a key with the colon on the next line", record(jsontext.KindString, 2, `"m"`)},
	}
	for _, tc := range yes {
		if !objectKeyAt(raw, tc.serr) {
			t.Errorf("%s: objectKeyAt = false at offset %d", tc.label, tc.serr.ByteOffset)
		}
	}
	no := []struct {
		label string
		serr  *jsonv2.SemanticError
	}{
		{"a value", record(jsontext.KindString, val, `"lots"`)},
		{"a quoted number", record(jsontext.KindString, quoted, `"5e4"`)},
		{"a number token", record(jsontext.KindNumber, key, `"lots"`)},
		{"no kind", record(0, key, `"lots"`)},
		// A string token always arrives with its quotes; without them it is not one.
		{"a token without quotes", record(jsontext.KindString, key, `lots`)},
		{"an empty record", record(jsontext.KindString, key, ``)},
		// The record must sit on the document it was made for.
		{"an offset off by one", record(jsontext.KindString, key+1, `"lots"`)},
		{"an offset beyond the document", record(jsontext.KindString, int64(len(raw)), `"lots"`)},
	}
	for _, tc := range no {
		if objectKeyAt(raw, tc.serr) {
			t.Errorf("%s: objectKeyAt = true at offset %d", tc.label, tc.serr.ByteOffset)
		}
	}
}

// TestClassifyTypeErrorChecksTheGoKind: the error's text alone does not make a tolerated leaf.
// The destination's Go kind is checked as well, so a bare "number" (a kind mismatch, which stays
// an error) can never be mistaken for a number the destination cannot represent.
func TestClassifyTypeErrorChecksTheGoKind(t *testing.T) {
	for _, tc := range []struct {
		name, value string
		typ         reflect.Type
		ok          bool
	}{
		{"a float for an int", "number 1.5", reflect.TypeFor[int64](), true},
		{"an exponent for an int", "number 5e4", reflect.TypeFor[int64](), true},
		{"an overflow for a float", "number 1e400", reflect.TypeFor[float64](), true},
		{"no literal: a kind mismatch", "number", reflect.TypeFor[int64](), false},
		{"no type", "number 1.5", nil, false},
		{"a string leaf", "number 5", reflect.TypeFor[string](), false},
		{"a bool leaf", "number 5", reflect.TypeFor[bool](), false},
		{"a struct leaf", "number 5", reflect.TypeFor[struct{}](), false},
		{"a slice leaf", "number 5", reflect.TypeFor[[]int64](), false},
		{"not a number at all", "string", reflect.TypeFor[int64](), false},
	} {
		if _, ok := classifyTypeError(&json.UnmarshalTypeError{Value: tc.value, Type: tc.typ}); ok != tc.ok {
			t.Errorf("%s: value %q, type %v: tolerated = %v, want %v", tc.name, tc.value, tc.typ, ok, tc.ok)
		}
	}
}

// TestUnmarshalRepairsUpToThePassBound: every bad leaf costs one pass, and the loop stops at
// maxPasses. The bound is far above any real payload, which has a handful of numeric leaves: a
// document with exactly that many bad leaves is repaired completely, and one more is reported as
// the leaf that is still unsolved.
func TestUnmarshalRepairsUpToThePassBound(t *testing.T) {
	build := func(n int) []byte {
		var b strings.Builder
		b.WriteString("{")
		for i := 0; i < n; i++ {
			if i > 0 {
				b.WriteString(",")
			}
			fmt.Fprintf(&b, `"k%03d":1.5`, i)
		}
		b.WriteString("}")
		return []byte(b.String())
	}
	var atBound map[string]*int64
	if err := Unmarshal(build(maxPasses), &atBound); err != nil || len(atBound) != maxPasses {
		t.Errorf("%d bad leaves: err=%v, %d decoded; want all of them tolerated", maxPasses, err, len(atBound))
	}
	for k, n := range atBound {
		if n != nil {
			t.Errorf("%s = %d, want null", k, *n)
		}
	}
	var pastBound map[string]*int64
	err := Unmarshal(build(maxPasses+1), &pastBound)
	if err == nil || !strings.Contains(err.Error(), fmt.Sprintf("k%03d", maxPasses)) {
		t.Errorf("%d bad leaves: err = %v, want the one past the bound reported", maxPasses+1, err)
	}
}

// mustTypeErr returns the decoder's error for raw as an UnmarshalTypeError.
func mustTypeErr(t *testing.T, raw []byte, v any) *json.UnmarshalTypeError {
	t.Helper()
	var ute *json.UnmarshalTypeError
	if err := json.Unmarshal(raw, v); !errors.As(err, &ute) {
		t.Fatalf("json.Unmarshal(%s) = %v, want *json.UnmarshalTypeError", raw, err)
	}
	return ute
}

// TestUnmarshalRepeatedKeyKeepsLaterValue: with a repeated key the decoder rejects the first value
// and the last one wins, as with json.Unmarshal. Only the rejected occurrence is replaced, so the
// later value is still decoded instead of the whole field being lost.
func TestUnmarshalRepeatedKeyKeepsLaterValue(t *testing.T) {
	var v struct {
		M map[string]int64 `json:"m"`
	}
	if err := Unmarshal([]byte(`{"m":{"a":1.5,"a":2}}`), &v); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	if v.M["a"] != 2 {
		t.Fatalf("m[a] = %d, want 2", v.M["a"])
	}
}

// TestUnmarshalCurrentProblemReported: when nothing can be done, the error names the problem
// that is still unsolved, never one an earlier pass already repaired.
func TestUnmarshalCurrentProblemReported(t *testing.T) {
	// A first pass repairs the real bad leaf; the second problem is one the document cannot be
	// changed for, because the leaf it names does not exist. The error returned must be that
	// second problem, not the first one that was already fixed.
	type shape struct {
		Good   int64        `json:"good"`
		Custom phantomError `json:"custom"`
		Keep   string       `json:"keep"`
	}
	var v shape
	err := Unmarshal([]byte(`{"good":1.5,"custom":1,"keep":"k"}`), &v)
	if err == nil {
		t.Fatal("Unmarshal err = nil, want the decoder's error")
	}
	// The reference is what the plain decoder says about the document with the repairable leaf
	// already repaired: that is the one problem still unsolved.
	var ref shape
	refErr := json.Unmarshal([]byte(`{"good":null,"custom":1,"keep":"k"}`), &ref)
	if refErr == nil {
		t.Fatal("json.Unmarshal on the repaired document must still report the phantom error")
	}
	if err.Error() != refErr.Error() {
		t.Fatalf("err = %v, want the unsolved problem: %v", err, refErr)
	}
}

// phantomError reports a numeric-leaf error for a path that does not exist in the document, so
// no repair can ever satisfy it.
type phantomError struct{}

func (phantomError) UnmarshalJSON([]byte) error {
	return &json.UnmarshalTypeError{Value: "number 2.5", Type: reflect.TypeFor[int64](), Field: "phantom.path"}
}

// TestUnmarshalQuotedNumberFields: `,string` numeric fields report the unquoted literal; an
// integral one is kept as a quoted integer and the others become null.
func TestUnmarshalQuotedNumberFields(t *testing.T) {
	var v struct {
		X int64 `json:"x,string"`
		Y int64 `json:"y,string"`
		Z int64 `json:"z,string"`
	}
	if err := Unmarshal([]byte(`{"x":"5e4","y":"1.5","z":"99999999999999999999999"}`), &v); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	if v.X != 50000 || v.Y != 0 || v.Z != 0 {
		t.Fatalf("got %+v, want X=50000 Y=0 Z=0", v)
	}
}

// TestUnmarshalValidPayloadUntouched: a valid payload decodes through the plain decoder; the
// repaired path must never run for it and the result must be byte-for-byte identical.
func TestUnmarshalValidPayloadUntouched(t *testing.T) {
	raw := []byte(`{"model":{"display_name":"K2"},"context_window":{"context_window_size":256000,"used_percentage":12.5,"total_cost_usd":0.4213,"nested":{"count":3},"tokens":[1,2,3]}}`)
	var got target
	if err := Unmarshal(raw, &got); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	var want target
	if err := json.Unmarshal(raw, &want); err != nil {
		t.Fatalf("json.Unmarshal: %v", err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Unmarshal = %+v, json.Unmarshal = %+v", got, want)
	}
}

// TestWalkLeavesIsExact drives the walk the fallback is built on: it visits every number and
// string VALUE with the path from the root to it, in document order, and never a member name.
func TestWalkLeavesIsExact(t *testing.T) {
	type visited struct {
		path []string
		text string
	}
	var got []visited
	raw := []byte(`{ "cw" : { "used_percentage" : 1.5 , "cost" : 2 , "s" : "x" } , "n" : [ 3 , null , true ] , "top" : 4 }`)
	if err := walkLeaves(raw, func(leaf leafSpan, path []string, val jsontext.Value) bool {
		got = append(got, visited{slices.Clone(path), string(val)})
		if string(raw[leaf.start:leaf.end]) != string(val) {
			t.Errorf("span %d:%d does not sit on %q", leaf.start, leaf.end, val)
		}
		return false
	}); err != nil {
		t.Fatalf("walkLeaves: %v", err)
	}
	want := []visited{
		{[]string{"cw", "used_percentage"}, "1.5"},
		{[]string{"cw", "cost"}, "2"},
		{[]string{"cw", "s"}, `"x"`},
		{[]string{"n", "0"}, "3"},
		{[]string{"top"}, "4"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("visited = %+v, want %+v", got, want)
	}
	// A member whose value is the literal is found although the member name spells it: the name
	// is not a leaf.
	var paths [][]string
	if err := walkLeaves([]byte(`{"1.5":1.5}`), func(leaf leafSpan, path []string, val jsontext.Value) bool {
		paths = append(paths, slices.Clone(path))
		return false
	}); err != nil {
		t.Fatalf("walkLeaves: %v", err)
	}
	if len(paths) != 1 || !reflect.DeepEqual(paths[0], []string{"1.5"}) {
		t.Fatalf("paths = %q, want one leaf under the member named 1.5", paths)
	}
	// A member NAME is never a leaf, whatever it spells: the dotted name is one path token.
	leaves := 0
	if err := walkLeaves([]byte(`{"a.b":1.5}`), func(leaf leafSpan, path []string, val jsontext.Value) bool {
		leaves++
		if len(path) != 1 || path[0] != "a.b" || string(val) != "1.5" {
			t.Errorf("leaf visited with path %q and value %q, want [a.b] 1.5", path, val)
		}
		return false
	}); err != nil {
		t.Fatalf("walkLeaves: %v", err)
	}
	if leaves != 1 {
		t.Fatalf("visited %d leaves, want 1", leaves)
	}
	// Stopping the walk at the first leaf leaves the rest unread.
	count := 0
	if err := walkLeaves([]byte(`[1,2,3]`), func(leaf leafSpan, path []string, val jsontext.Value) bool {
		count++
		return true
	}); err != nil {
		t.Fatalf("walkLeaves: %v", err)
	}
	if count != 1 {
		t.Fatalf("visited %d leaves after stop, want 1", count)
	}
	// The quoted flag tells a `,string` value from a number.
	var quoted []bool
	if err := walkLeaves([]byte(`{"p":"5","n":5}`), func(leaf leafSpan, path []string, val jsontext.Value) bool {
		quoted = append(quoted, leaf.quoted)
		return false
	}); err != nil {
		t.Fatalf("walkLeaves: %v", err)
	}
	if !reflect.DeepEqual(quoted, []bool{true, false}) {
		t.Fatalf("quoted = %v, want [true false]", quoted)
	}
	// A document with repeated members is walked as written: both values are visited.
	count = 0
	if err := walkLeaves([]byte(`{"a":1,"a":2}`), func(leaf leafSpan, path []string, val jsontext.Value) bool {
		count++
		return false
	}); err != nil {
		t.Fatalf("walkLeaves: %v", err)
	}
	if count != 2 {
		t.Fatalf("visited %d leaves of a document with a repeated member, want 2", count)
	}
}

// TestLeafReplacementIsExact covers what an offending leaf becomes, for the splice and the walk
// alike: a whole number that fits an integer field keeps its value, a `,string` leaf stays quoted,
// and anything else becomes null.
func TestLeafReplacementIsExact(t *testing.T) {
	i64 := reflect.TypeFor[int64]()
	u8 := reflect.TypeFor[uint8]()
	f64 := reflect.TypeFor[float64]()
	for _, tc := range []struct {
		quoted  bool
		literal string
		typ     reflect.Type
		want    string
	}{
		{false, "50000.0", i64, "50000"},
		{false, "5e4", i64, "50000"},
		{false, "9007199254740993.0", i64, "9007199254740993"},
		{false, "-0.0", u8, "0"},
		{false, "256.0", u8, "null"},
		{false, "1.5", i64, "null"},
		{false, "1e400", i64, "null"},
		{false, "50000.0", f64, "null"}, // not an integer field: never rewritten
		{false, "1e400", f64, "null"},
		{true, "50000.0", i64, `"50000"`},
		{true, "1.5", i64, "null"},
	} {
		problem := typeProblem{literal: tc.literal, ute: &json.UnmarshalTypeError{Type: tc.typ}}
		if got := leafReplacement(tc.quoted, problem); got != tc.want {
			t.Errorf("leafReplacement(quoted=%v, %q, %s) = %s, want %s", tc.quoted, tc.literal, tc.typ, got, tc.want)
		}
	}
}

// TestLocateMatchesAWholePath checks the fallback directly: it changes the leaf whose whole path
// and literal spell the problem, never one whose path merely ends the same way, and the healthiest
// of look-alikes is left as it is.
func TestLocateMatchesAWholePath(t *testing.T) {
	type cw struct {
		UsedPercentage *int64 `json:"used_percentage"`
	}
	type doc struct {
		CW             *cw              `json:"cw"`
		UsedPercentage *int64           `json:"used_percentage"`
		Deep           *cw              `json:"deep"`
		Dotted         map[string]int64 `json:"dotted"`
		Cost           *int64           `json:"cost"`
		Items          []cw             `json:"items"`
	}
	for _, tc := range []struct {
		name, raw, want string
	}{
		{
			name: "exact path, not the suffix",
			// Only the nested leaf under "cw" has path "cw.used_percentage"; the top-level 9
			// does not match, although its path ends with the same text, and neither does the leaf
			// under "deep", whose path has the same suffix but a longer prefix.
			raw:  `{"cw":{"used_percentage":1e400},"used_percentage":9,"deep":{"cw":{"used_percentage":1e400}}}`,
			want: `{"cw":{"used_percentage":null},"used_percentage":9,"deep":{"cw":{"used_percentage":1e400}}}`,
		},
		{
			name: "the same shape with a unique literal",
			raw:  `{"cw":{"used_percentage":1e400},"used_percentage":9,"deep":{"cw":{"used_percentage":7}}}`,
			want: `{"cw":{"used_percentage":null},"used_percentage":9,"deep":{"cw":{"used_percentage":7}}}`,
		},
		{
			name: "a dotted key is one path token",
			// "dotted.a.b" names the KEY "a.b" under "dotted" and the path dotted -> a -> b
			// alike; with one literal matching, that leaf is the one.
			raw:  `{"dotted":{"a.b":1.5},"cost":2}`,
			want: `{"dotted":{"a.b":null},"cost":2}`,
		},
		{
			name: "a sibling with the same suffix stays",
			raw:  `{"items":[{"used_percentage":1.5},{"used_percentage":5}]}`,
			want: `{"items":[{"used_percentage":null},{"used_percentage":5}]}`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRepairer(reflect.TypeFor[doc]())
			v := new(doc)
			problem, ok := classifyTypeError(json.Unmarshal([]byte(tc.raw), v))
			if !ok {
				t.Fatalf("the plain decoder must report a numeric problem for %s", tc.raw)
			}
			fixed, next := r.locate([]byte(tc.raw), problem)
			if fixed == nil {
				t.Fatalf("locate changed nothing for %+v", problem)
			}
			if string(fixed) != tc.want {
				t.Fatalf("locate = %s, want %s", fixed, tc.want)
			}
			if err := json.Unmarshal(fixed, new(doc)); err != nil || next != nil {
				t.Fatalf("the result must decode: err=%v next=%v", err, next)
			}
		})
	}
}

// TestLocateRefusesWhatItCannotTellApart: when two leaves spell the flattened path and the literal
// alike, the decoders decide. A change that leaves their view of the document where it was is not
// an advance, and the leaf that does move it is taken.
func TestLocateRefusesWhatItCannotTellApart(t *testing.T) {
	type nested struct {
		B *int64 `json:"b"`
	}
	type doc struct {
		Dotted map[string]int64 `json:"dotted"`
		AB     *nested          `json:"dotted.a"`
	}
	// {"dotted":{"a.b":1.5},"dotted.a":{"b":1.5}}: both leaves spell "dotted.a.b" and "1.5". The
	// decoder walks members in document order, so the FIRST offending one is reported; changing
	// it moves the plain decoder to the second, and it is taken. Changing the second would leave
	// the first error unchanged, so it is refused.
	r := newRepairer(reflect.TypeFor[doc]())
	raw := []byte(`{"dotted":{"a.b":1.5},"dotted.a":{"b":1.5}}`)
	var v doc
	if err := json.Unmarshal(raw, &v); err == nil {
		t.Fatal("the plain decoder must reject the document")
	}
	problem, ok := classifyTypeError(json.Unmarshal(raw, &v))
	if !ok {
		t.Fatalf("no numeric problem reported for %s", raw)
	}
	fixed, next := r.locate(raw, problem)
	if fixed == nil {
		t.Fatal("locate changed nothing although one leaf moves the decoder's view")
	}
	if want := `{"dotted":{"a.b":null},"dotted.a":{"b":1.5}}`; string(fixed) != want {
		t.Fatalf("locate = %s, want %s", fixed, want)
	}
	if classify, _ := classifyTypeError(next); classify.ute.Field != "dotted.a.b" {
		t.Fatalf("next = %v, want the problem at the second leaf", next)
	}
}

// TestUnmarshalObjectKeyIsNeverSpliced: a map key that cannot be converted to the map's key type
// is reported by the decoder with the same kind and offset as the value of a `,string` field, and
// the first version of the repair turned such a KEY into a bare null, producing
// `{"m":{null:1}}` and a bogus syntax error. A key is never touched: the decoder's own error is
// returned, exactly as json.Unmarshal reports it.
func TestUnmarshalObjectKeyIsNeverSpliced(t *testing.T) {
	type intKeyed struct {
		M    map[int64]int64 `json:"m"`
		Keep *int64          `json:"keep"`
	}
	for name, raw := range map[string]string{
		"non-numeric key": `{"keep":1,"m":{"lots":1}}`,
		"fractional key":  `{"keep":1,"m":{"7.5":1}}`,
		"overflowing key": `{"keep":1,"m":{"1e400":1}}`,
		"integral float key that used to be renumbered": `{"keep":1,"m":{"5e4":1}}`,
	} {
		t.Run(name, func(t *testing.T) {
			var got intKeyed
			err := Unmarshal([]byte(raw), &got)
			var plain intKeyed
			wantErr := json.Unmarshal([]byte(raw), &plain)
			if err == nil {
				t.Fatalf("a key that is not a valid %s must stay an error; decoded m=%v keep=%v", "int64", got.M, *got.Keep)
			}
			var ute *json.UnmarshalTypeError
			if !errors.As(err, &ute) {
				t.Fatalf("error must be the decoder's type error, not a manufactured one: %v", err)
			}
			if err.Error() != wantErr.Error() {
				t.Errorf("error text drifted from json.Unmarshal:\n got %v\nwant %v", err, wantErr)
			}
		})
	}
	// A real `,string` VALUE is still handled: a whole number is kept, anything else becomes null.
	var q struct {
		P *int64 `json:"p,string"`
		N *int64 `json:"n,string"`
	}
	if err := Unmarshal([]byte(`{"p":"5e4","n":"7.5"}`), &q); err != nil || q.P == nil || *q.P != 50000 || q.N != nil {
		t.Fatalf(`,string values: err=%v p=%v n=%v (want 50000 / nil)`, err, q.P, q.N)
	}
}

// TestUnmarshalKeyEchoedByItsValueIsNeverSpliced: the guard for a bad map key used to look the
// pointer up and compare the member's VALUE with the offending literal. That works only while the
// two differ: in {"m":{"lots":"lots"}} decoded into map[int64]string the key and the value are the
// same string, the guard let the KEY through and the repair rewrote the document to
// {"m":{null:"lots"}} (a fabricated syntax error) or {"m":{"50000":"5e4"}} (a key that does not
// exist in the input, decoded without any error). The key is now told from a value by the
// document's syntax, so every such document fails exactly as json.Unmarshal reports it.
func TestUnmarshalKeyEchoedByItsValueIsNeverSpliced(t *testing.T) {
	t.Run("map[int64]string", func(t *testing.T) {
		for _, raw := range []string{
			`{"m":{"lots":"lots"}}`,
			`{"m":{"5e4":"5e4"}}`,
			`{"m":{"7.5":"7.5"}}`,
			`{"m":{"1e400":"1e400"}}`,
			`{ "m" : { "lots" : "lots" , "keep" : "1" } }`,
		} {
			assertKeyErrorUntouched[struct {
				M map[int64]string `json:"m"`
			}](t, raw)
		}
	})
	t.Run("other key types", func(t *testing.T) {
		assertKeyErrorUntouched[struct {
			M map[int64]any             `json:"m"`
			N map[int64]json.Number     `json:"n"`
			U map[uint8]json.RawMessage `json:"u"`
			F map[float32]string        `json:"f"`
			D map[float64]string        `json:"d"`
		}](t, `{"m":{"5e4":"5e4"},"n":{"lots":"lots"},"u":{"255.0":"255.0"},"f":{"1e40":"1e40"},"d":{"1e400":"1e400"}}`)
		assertKeyErrorUntouched[struct {
			U map[uint8]string `json:"u"`
		}](t, `{"u":{"256":"256"}}`)
	})
	t.Run("through indirections", func(t *testing.T) {
		assertKeyErrorUntouched[map[int64]string](t, `{"5e4":"5e4"}`)
		assertKeyErrorUntouched[[]map[int64]string](t, `[{"lots":"lots"}]`)
		assertKeyErrorUntouched[struct {
			X struct {
				Y map[int64]string `json:"y"`
			} `json:"x"`
			O map[string]map[int64]string `json:"o"`
		}](t, `{"x":{"y":{"lots":"lots"}},"o":{"k":{"5e4":"5e4"}}}`)
	})
	t.Run("after another leaf was repaired", func(t *testing.T) {
		// The first pass repairs n; the key error that remains is the problem still unsolved, so
		// the error must name it, as the plain decoder names it on the repaired document.
		type shape struct {
			N int64            `json:"n"`
			M map[int64]string `json:"m"`
		}
		for raw, repaired := range map[string]string{
			`{"n":1.5,"m":{"lots":"lots"}}`: `{"n":null,"m":{"lots":"lots"}}`,
			`{"m":{"lots":"lots"},"n":1.5}`: `{"m":{"lots":"lots"},"n":1.5}`,
			`{"n":1.5,"m":{"5e4":"5e4"}}`:   `{"n":null,"m":{"5e4":"5e4"}}`,
		} {
			var got shape
			err := Unmarshal([]byte(raw), &got)
			if err == nil {
				t.Fatalf("Unmarshal(%s) err = nil, m=%v; want the key error", raw, got.M)
			}
			var plain shape
			want := json.Unmarshal([]byte(repaired), &plain)
			if want == nil || err.Error() != want.Error() {
				t.Fatalf("Unmarshal(%s) err = %v, want the unsolved problem: %v", raw, err, want)
			}
		}
	})
	t.Run("the repair leaves the key alone", func(t *testing.T) {
		// Directly: neither the splice nor the path fallback may touch the document for a key.
		type shape struct {
			M map[int64]string `json:"m"`
		}
		for _, raw := range []string{`{"m":{"lots":"lots"}}`, `{"m":{"5e4":"5e4"}}`} {
			var v shape
			serr, _ := newRepairer(reflect.TypeOf(v)).engineError([]byte(raw))
			if serr == nil {
				t.Fatalf("the engine must report a position for %s", raw)
			}
			if serr.JSONKind != jsontext.KindString || !objectKeyAt([]byte(raw), serr) {
				t.Fatalf("engine says kind %v at offset %d; objectKeyAt must see the key there", serr.JSONKind, serr.ByteOffset)
			}
			problem, ok := engineProblem([]byte(raw), serr)
			if ok {
				t.Fatalf("a key error was taken for a numeric leaf: %+v", problem)
			}
			if fixed, spliced := spliceLeaf([]byte(raw), serr, typeProblem{ute: mustTypeErr(t, []byte(raw), &v), literal: "lots"}); spliced {
				t.Fatalf("spliceLeaf(%s) rewrote the key: %s", raw, fixed)
			}
			// And nothing in the walk picks a key: the path below the map has no leaf that spells
			// the key's path with the key's text as a VALUE.
			r := newRepairer(reflect.TypeOf(v))
			keyProblem, ok := classifyTypeError(json.Unmarshal([]byte(raw), &v))
			if !ok {
				t.Fatalf("json.Unmarshal(%s) must report a numeric-leaf error", raw)
			}
			if fixed, _ := r.locate([]byte(raw), keyProblem); fixed != nil {
				t.Fatalf("locate(%s) rewrote a key: %s", raw, fixed)
			}
		}
		// A `,string` VALUE is not a key even when a member with that name exists alongside it.
		var q struct {
			P *int64 `json:"p,string"`
		}
		raw := []byte(`{ "p" : "5e4" , "lots" : 1 }`)
		problem, serr := locatedProblem(t, raw, &q)
		if serr.JSONKind != jsontext.KindString {
			t.Fatalf("the engine must report the quoted literal, got serr=%+v", serr)
		}
		if objectKeyAt(raw, serr) {
			t.Fatalf("objectKeyAt took the value %s at offset %d for a key", serr.JSONValue, serr.ByteOffset)
		}
		if fixed, spliced := spliceLeaf(raw, serr, problem); !spliced || string(fixed) != `{ "p" : "50000" , "lots" : 1 }` {
			t.Fatalf("spliceLeaf = %s (spliced=%v), want the ,string value repaired in place", fixed, spliced)
		}
	})
}

// assertKeyErrorUntouched decodes raw, whose map key the destination cannot take, into T and
// requires hostjson.Unmarshal to fail exactly as json.Unmarshal does.
func assertKeyErrorUntouched[T any](t *testing.T, raw string) {
	t.Helper()
	var got, plain T
	err := Unmarshal([]byte(raw), &got)
	want := json.Unmarshal([]byte(raw), &plain)
	if err == nil {
		t.Fatalf("Unmarshal(%s) err = nil, decoded %v; want the key error", raw, anyToText(got))
	}
	var ute *json.UnmarshalTypeError
	if !errors.As(err, &ute) {
		t.Fatalf("Unmarshal(%s) error must be the decoder's type error, not a manufactured one: %v", raw, err)
	}
	if want == nil || err.Error() != want.Error() {
		t.Errorf("Unmarshal(%s) error drifted from json.Unmarshal:\n got %v\nwant %v", raw, err, want)
	}
}

func anyToText(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// TestUnmarshalQuotedNonNumberStaysTolerated pins a known, deliberate deviation: a `,string`
// field whose text is not a number at all is tolerated (nulled) rather than rejected, because the
// standard library labels that failure "number <literal>" exactly like an out-of-range number.
// No host payload uses `,string`; the test exists so a change here is a decision, not an accident.
func TestUnmarshalQuotedNonNumberStaysTolerated(t *testing.T) {
	type q struct {
		P *int64 `json:"p,string"`
	}
	for _, text := range []string{`"abc"`, `"1abc"`, `"0x10"`, `"NaN"`} {
		var got q
		err := Unmarshal([]byte(`{"p":`+text+`}`), &got)
		if err != nil || got.P != nil {
			t.Errorf("p=%s: err=%v p=%v; want tolerated as null", text, err, got.P)
		}
	}
}

// TestUnmarshalQuotedNumberExponentBound pins where the exact decimal parser stops. A literal
// with an exponent beyond maxExponent is never taken apart: nothing but zero could fit, and zero
// in that spelling is tolerated as null like every other such number instead of being rebuilt.
func TestUnmarshalNumberExponentBound(t *testing.T) {
	type q struct {
		P *int64 `json:"p,string"`
	}
	for _, tc := range []struct {
		text    string
		wantNil bool
	}{
		{`"0e400"`, false}, // at the bound: read as the whole number it is
		{`"0e401"`, true},
		{`"0e-401"`, true},
		{`"5e400"`, true}, // overflows, whatever the exponent adds up to
		{`"10e-401"`, true},
	} {
		var got q
		if err := Unmarshal([]byte(`{"p":`+tc.text+`}`), &got); err != nil {
			t.Errorf("p=%s: err=%v", tc.text, err)
			continue
		}
		if (got.P == nil) != tc.wantNil {
			t.Errorf("p=%s: p=%v, want nil: %v", tc.text, got.P, tc.wantNil)
		}
	}
	// The same bound for a bare number: the decoder rejects 0e401 for an int field like any
	// other float spelling, and it is treated the same way.
	for _, tc := range []struct {
		text    string
		wantNil bool
	}{
		{`0e400`, false},
		{`0e401`, true},
		{`0e-401`, true},
	} {
		var v struct {
			N *int64 `json:"n"`
		}
		if err := Unmarshal([]byte(`{"n":`+tc.text+`}`), &v); err != nil {
			t.Errorf("n=%s: err=%v", tc.text, err)
			continue
		}
		if (v.N == nil) != tc.wantNil {
			t.Errorf("n=%s: n=%v, want nil: %v", tc.text, v.N, tc.wantNil)
		}
	}
}

// TestUnmarshalHugeExponentDigitsDoNotWrapAround: the exponent is no longer accumulated once it is
// clearly beyond maxExponent. Accumulated to the last digit it would wrap around when it overflows
// the int that holds it: 1e18446744073709551616 (2^64) reads as 1e0, a whole number of 1;
// 1e18446744073709551625 reads as 1e9, and 1.0000000005e18446744073709551625 as 1000000000.5. Each
// of them was rebuilt into the payload as that number, in every kind of field. They are beyond the
// bound: an integer field gets null, and a float field what the number is, overflow (null) or
// underflow (zero), never a different number.
func TestUnmarshalHugeExponentDigitsDoNotWrapAround(t *testing.T) {
	for _, exp := range []string{"18446744073709551616", "18446744073709551625", "36893488147419103232", "18446744073709552616"} {
		for _, tc := range []struct {
			mantissa, sign string
			zero           bool
		}{
			{"1", "", false}, {"-1", "", false}, {"1.5", "", false}, {"1.0000000005", "", false}, {"0", "", true}, {"-0.0", "", true},
			{"1", "-", true}, {"-1", "-", true}, {"1.5", "-", true}, {"1.0000000005", "-", true}, {"0", "-", true}, {"-0.0", "-", true},
			{"1", "+", false}, {"1.0000000005", "+", false}, {"0", "+", true},
		} {
			text := tc.mantissa + "e" + tc.sign + exp
			raw := []byte(`{"n":` + text + `,"q":"` + text + `"}`)
			var ints struct {
				N *int64 `json:"n"`
				Q *int64 `json:"q,string"`
			}
			if err := Unmarshal(raw, &ints); err != nil || ints.N != nil || ints.Q != nil {
				t.Errorf("%s: ints = %v, %v (err %v), want null", text, ints.N, ints.Q, err)
			}
			var floats struct {
				N *float64 `json:"n"`
				Q *float64 `json:"q,string"`
			}
			if err := Unmarshal(raw, &floats); err != nil {
				t.Errorf("%s: floats: %v", text, err)
				continue
			}
			if !tc.zero {
				if floats.N != nil || floats.Q != nil {
					t.Errorf("%s: floats = %v, %v, want null: the number overflows", text, derefFloat(floats.N), derefFloat(floats.Q))
				}
				continue
			}
			for _, got := range []struct {
				name string
				v    *float64
			}{{"n", floats.N}, {"q", floats.Q}} {
				if got.v == nil || *got.v != 0 || math.IsInf(*got.v, 0) {
					t.Errorf("%s: floats.%s = %v, want zero: the number underflows", text, got.name, derefFloat(got.v))
				}
			}
		}
	}
}

func derefFloat(f *float64) float64 {
	if f == nil {
		return math.NaN()
	}
	return *f
}

// TestUnmarshalQuotedEmptyStringIsNotRepaired: the decoder labels an empty `,string` value
// "number " with no literal, exactly like an out-of-range number. There is nothing to repair
// without a literal, so the decoder's own error is returned, byte for byte.
func TestUnmarshalQuotedEmptyStringIsNotRepaired(t *testing.T) {
	type q struct {
		P *int64 `json:"p,string"`
	}
	raw := []byte(`{"p":""}`)
	var got, plain q
	err := Unmarshal(raw, &got)
	want := json.Unmarshal(raw, &plain)
	if err == nil || want == nil || err.Error() != want.Error() {
		t.Errorf("err = %v, want the plain decoder's %v", err, want)
	}
}

// TestUnmarshalQuotedNumberWithEscapesIsSplicedInPlace drives the escaped `,string` token through
// Unmarshal. "\u0030e4" spells 50e4, and the engine reports the decoded text, which is not what the
// document holds at that offset; the splice compares the decoded text and replaces the token's own
// bytes, so no walk is needed. The healthy sibling is untouched.
func TestUnmarshalQuotedNumberWithEscapesIsSplicedInPlace(t *testing.T) {
	type q struct {
		K *int64 `json:"k"`
		P *int64 `json:"p,string"`
	}
	var got q
	r := newRepairer(reflect.TypeFor[q]())
	if err := Unmarshal([]byte(`{"k":7,"p":"5\u0030e4"}`), &got); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	if got.K == nil || *got.K != 7 || got.P == nil || *got.P != 500000 {
		t.Errorf("got %+v, want K=7 P=500000", got)
	}
	_ = r
}

// TestUnmarshalOutOfRangeInFreeFormFieldIsNull: a number no float64 can hold, inside an any, a
// map[string]any or a []any, is a numeric leaf like any other. It becomes null and the rest of the
// document decodes, where the plain decoder fails the whole payload.
func TestUnmarshalOutOfRangeInFreeFormFieldIsNull(t *testing.T) {
	var a struct {
		I any `json:"i"`
	}
	if err := Unmarshal([]byte(`{"i":1e400}`), &a); err != nil || a.I != nil {
		t.Errorf("struct field: err=%v i=%v, want nil without an error", err, a.I)
	}
	var m map[string]any
	if err := Unmarshal([]byte(`{"a":1e400,"b":2}`), &m); err != nil || m["a"] != nil || m["b"] != float64(2) {
		t.Errorf("map: err=%v m=%v, want a=nil b=2", err, m)
	}
	var s []any
	if err := Unmarshal([]byte(`[1e400,2]`), &s); err != nil || len(s) != 2 || s[0] != nil || s[1] != float64(2) {
		t.Errorf("slice: err=%v s=%v, want [null 2]", err, s)
	}
}
