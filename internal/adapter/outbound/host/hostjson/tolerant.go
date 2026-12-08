// Package hostjson decodes status-line JSON payloads sent by agent hosts on stdin.
//
// A host's payload is untrusted, version-drifting input: a new host release may start sending a
// float where an int used to be, or a number that overflows the Go type the payload struct uses.
// With a plain json.Unmarshal any single such field fails the WHOLE decode and the status line
// goes blank. Unmarshal keeps the contract strict for malformed JSON (so tests catch real
// contract breaks) but degrades gracefully for one bad field: it retries with every numeric
// leaf that the target cannot represent replaced by null, so the rest of the payload still renders.
package hostjson

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
)

// Unmarshal decodes raw into v like json.Unmarshal. If that fails because a numeric value cannot
// be represented by the destination type (overflow, or a float where an int is expected), it
// neutralises only the offending numbers and retries once. Syntax errors and type mismatches on
// non-numeric fields are returned unchanged.
func Unmarshal(raw []byte, v any) error {
	err := json.Unmarshal(raw, v)
	if err == nil {
		return nil
	}
	if !isNumericTypeError(err) {
		return err
	}
	// Second pass with UseNumber so numbers are preserved verbatim and can be inspected.
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var generic any
	if dErr := dec.Decode(&generic); dErr != nil {
		return err
	}
	fixed, changed := neutraliseBadNumbers(generic, "", err)
	if !changed {
		return err
	}
	reencoded, mErr := json.Marshal(fixed)
	if mErr != nil {
		return err
	}
	if rErr := json.Unmarshal(reencoded, v); rErr != nil {
		// Still failing (another field): report the original problem rather than a confusing re-encoded one.
		return err
	}
	return nil
}

// isNumericTypeError reports whether err is a json.UnmarshalTypeError about a number value.
func isNumericTypeError(err error) bool {
	var ute *json.UnmarshalTypeError
	if !errors.As(err, &ute) {
		return false
	}
	return strings.HasPrefix(strings.TrimSpace(ute.Value), "number")
}

// badFieldPath extracts the JSON field path ("context_window.used_percentage") from a
// json.UnmarshalTypeError, or "" when unavailable. The path is relative to the struct's own
// json tags and therefore matches the keys we see in the generic document.
func badFieldPath(err error) string {
	var ute *json.UnmarshalTypeError
	if !errors.As(err, &ute) {
		return ""
	}
	return strings.TrimSpace(ute.Field)
}

// neutraliseBadNumbers walks doc and replaces every numeric leaf whose value the decoder rejected
// with nil. It keys off the failing field path when available, and otherwise falls back to
// neutralising every number that overflows float64 (the only shape a float target rejects).
func neutraliseBadNumbers(doc any, prefix string, orig error) (any, bool) {
	switch node := doc.(type) {
	case map[string]any:
		changed := false
		out := make(map[string]any, len(node))
		for k, child := range node {
			childPath := k
			if prefix != "" {
				childPath = prefix + "." + k
			}
			fixed, c := neutraliseBadNumbers(child, childPath, orig)
			out[k] = fixed
			changed = changed || c
		}
		return out, changed
	case []any:
		changed := false
		out := make([]any, len(node))
		for i, child := range node {
			// json.UnmarshalTypeError spells array elements as "field.1"; mirror that so a single
			// bad element can be located precisely.
			childPath := fmt.Sprintf("%s.%d", prefix, i)
			fixed, c := neutraliseBadNumbers(child, childPath, orig)
			out[i] = fixed
			changed = changed || c
		}
		return out, changed
	case json.Number:
		if isBadNumber(node, prefix, orig) {
			return nil, true
		}
		return node, false
	}
	return doc, false
}

func isBadNumber(n json.Number, path string, orig error) bool {
	// Field-specific failure (e.g. "number 12.5 into int"): only that leaf is wrong.
	if bad := badFieldPath(orig); bad != "" {
		return path == bad || strings.HasSuffix(bad, path)
	}
	// Whole-value failure: the number itself is unrepresentable (e.g. 1e400).
	_, err := strconv.ParseFloat(n.String(), 64)
	return err != nil || math.IsInf(parseFloatOrZero(n), 0)
}

func parseFloatOrZero(n json.Number) float64 {
	f, err := n.Float64()
	if err != nil {
		return 0
	}
	return f
}
