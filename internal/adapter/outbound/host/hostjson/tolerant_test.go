package hostjson

import (
	"encoding/json"
	"math"
	"testing"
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
	var roundtrip any
	if err := json.Unmarshal(raw, &roundtrip); err == nil {
		// json.Unmarshal with a plain target accepts 1e400? It must not for float64; this branch is informational.
		_ = roundtrip
	}
}
