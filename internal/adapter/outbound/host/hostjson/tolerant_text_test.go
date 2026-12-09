package hostjson

import (
	"encoding/json"
	"reflect"
	"testing"
)

// textNumber is a string whose own UnmarshalText decodes its text as a number: the second kind of
// method a failing leaf can sit behind (UnmarshalJSON is the first, in the tests above).
type textNumber struct{ n int64 }

func (t *textNumber) UnmarshalText(b []byte) error { return json.Unmarshal(b, &t.n) }

// TestUnmarshalLeafBehindATextUnmarshaler: a number that cannot be represented behind a member with
// its own UnmarshalText is repaired like one behind a member with its own UnmarshalJSON. The leaf
// is the member itself, a quoted token: it is compared by its decoded text and replaced by null, or
// by the whole number it is, quoted. Into a pointer the decoder turns null into nil without calling
// the method; into a value it leaves the value alone, so a fresh destination holds the zero value.
func TestUnmarshalLeafBehindATextUnmarshaler(t *testing.T) {
	type doc struct {
		A string                 `json:"a"`
		T *textNumber            `json:"t"`
		M map[string]*textNumber `json:"m"`
		N int64                  `json:"n"`
	}
	// What a decoded document holds, comparable with reflect.DeepEqual.
	type shape struct {
		A string
		T *int64
		M map[string]*int64
		N int64
	}
	shapeOf := func(d doc) shape {
		s := shape{A: d.A, N: d.N}
		if d.T != nil {
			s.T = &d.T.n
		}
		if d.M != nil {
			s.M = make(map[string]*int64, len(d.M))
			for k, v := range d.M {
				if v != nil {
					s.M[k] = &v.n
				} else {
					s.M[k] = nil
				}
			}
		}
		return s
	}
	for _, tc := range []struct {
		name string
		raw  string
		want shape
	}{
		{name: "not whole: null, which is nil", raw: `{"a":"x","t":"1.5","n":3}`,
			want: shape{A: "x", N: 3}},
		{name: "whole: the number it is", raw: `{"a":"x","t":"50000.0","n":3}`,
			want: shape{A: "x", T: i64(50000), N: 3}},
		{name: "out of range: null, which is nil", raw: `{"a":"x","t":"1e400","n":3}`,
			want: shape{A: "x", N: 3}},
		// The token is compared by its decoded text, and its own bytes are replaced.
		{name: "escaped: found by the decoded text", raw: `{"a":"x","t":"1\u002e5","n":3}`,
			want: shape{A: "x", N: 3}},
		// The later member is the one in effect, as with any reader.
		{name: "repeated, the later one is fine", raw: `{"t":"1.5","t":"7","n":3}`,
			want: shape{T: i64(7), N: 3}},
		{name: "repeated, the later one fails", raw: `{"t":"7","t":"1.5","n":3}`,
			want: shape{N: 3}},
		// Under a map every member has offsets of its own; each is repaired where it lies.
		{name: "in a map", raw: `{"m":{"k":"1.5","b":"3"},"n":3}`,
			want: shape{M: map[string]*int64{"k": nil, "b": i64(3)}, N: 3}},
	} {
		var got doc
		if err := Unmarshal([]byte(tc.raw), &got); err != nil {
			t.Errorf("%s: %s: Unmarshal = %v, want repaired", tc.name, tc.raw, err)
			continue
		}
		if have := shapeOf(got); !reflect.DeepEqual(have, tc.want) {
			t.Errorf("%s: %s: got %+v, want %+v", tc.name, tc.raw, have, tc.want)
		}
	}

	// Into a value the method is not called for null, and a fresh destination holds its zero value.
	type valDoc struct {
		A string     `json:"a"`
		T textNumber `json:"t"`
		N int64      `json:"n"`
	}
	for _, tc := range []struct {
		raw  string
		want int64
	}{
		{`{"a":"x","t":"1.5","n":3}`, 0},
		{`{"a":"x","t":"50000.0","n":3}`, 50000},
	} {
		var got valDoc
		if err := Unmarshal([]byte(tc.raw), &got); err != nil || got.T.n != tc.want || got.A != "x" || got.N != 3 {
			t.Errorf("%s: err=%v a=%q t=%d n=%d, want the number %d and the siblings kept", tc.raw, err, got.A, got.T.n, got.N, tc.want)
		}
	}

	// Everything the method reports for another reason is the decoder's to report: the repair
	// changes nothing and returns the error exactly as json.Unmarshal does.
	for _, raw := range []string{
		`{"a":"x","t":"x","n":3}`,       // not a number
		`{"a":"x","t":7,"n":3}`,         // not a string: the wrong kind
		`{"a":"x","t":{"x":1.5},"n":3}`, // not a string either
	} {
		var got, plain doc
		err := Unmarshal([]byte(raw), &got)
		want := json.Unmarshal([]byte(raw), &plain)
		if err == nil || errText(err) != errText(want) {
			t.Errorf("%s: err = %v, want the plain decoder's %v", raw, err, want)
		}
	}
}

// i64 returns a pointer to v, for a row of a table.
func i64(v int64) *int64 { return &v }
