package app

import (
	"bytes"
	"encoding/json"
	"io"
	"math/big"
	"net/url"
	"strconv"
	"strings"
)

const (
	maxJSSafeInt     int64 = (1 << 53) - 1 // 9007199254740991
	maxLinkHrefBytes       = 8192
)

var validUiTreeIconNames = map[string]struct{}{
	"check":         {},
	"x":             {},
	"error":         {},
	"warning":       {},
	"info":          {},
	"clock":         {},
	"circle":        {},
	"empty-circle":  {},
	"circle-dashed": {},
	"arrow-up":      {},
	"arrow-down":    {},
	"arrow-left":    {},
	"arrow-right":   {},
	"timer":         {},
	"branch":        {},
	"code":          {},
}

var boxRowOnlyProps = []string{"wrap", "rowGap", "background", "justify"}

// isValidUiTreeJSON validates a Codex UiTree JSON payload against the frozen root protocol
// constraints of statusline.d.ts without importing any adapter package (preserving app layer purity).
func isValidUiTreeJSON(raw []byte) bool {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || !json.Valid(trimmed) {
		return false
	}

	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.UseNumber()

	var root any
	if err := dec.Decode(&root); err != nil {
		return false
	}
	// Reject trailing garbage after the root JSON value.
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return false
	}

	switch v := root.(type) {
	case nil:
		// Legal empty UiTree ("null").
		return true
	case string:
		// Legal plain string fallback root (e.g., "ok").
		return true
	case map[string]any:
		return isValidUiTreeRootElement(v)
	default:
		// Reject booleans (true/false), numbers (123), and arrays.
		return false
	}
}

func isValidUiTreeRootElement(obj map[string]any) bool {
	typ, ok := obj["type"].(string)
	if !ok {
		return false
	}

	switch typ {
	case "row", "col":
		props, ok := obj["props"].(map[string]any)
		if !ok || !isNonNegJSSafeInt(props["gap"]) {
			return false
		}
		_, hasChildren := obj["children"].([]any)
		return hasChildren

	case "box":
		props, ok := obj["props"].(map[string]any)
		if !ok || !isNonNegJSSafeInt(props["gap"]) {
			return false
		}
		if _, hasChildren := obj["children"].([]any); !hasChildren {
			return false
		}
		dir := "col"
		if rawDir, exists := props["direction"]; exists {
			s, isStr := rawDir.(string)
			if !isStr || (s != "row" && s != "col") {
				return false
			}
			dir = s
		}
		if dir == "col" {
			for _, rowProp := range boxRowOnlyProps {
				if _, exists := props[rowProp]; exists {
					return false
				}
			}
		}
		return true

	case "badge":
		children, ok := obj["children"].([]any)
		if !ok {
			return false
		}
		return isValidBadgeChildren(children)

	case "icon":
		return isValidIconElement(obj)

	case "link":
		props, ok := obj["props"].(map[string]any)
		if !ok {
			return false
		}
		href, ok := props["href"].(string)
		if !ok || !isValidLinkHref(href) {
			return false
		}
		_, hasChildren := obj["children"].([]any)
		return hasChildren

	case "list":
		children, ok := obj["children"].([]any)
		if !ok {
			return false
		}
		for _, ch := range children {
			if ch == nil {
				return false
			}
		}
		return true

	case "spacer":
		if rawCh, exists := obj["children"]; exists {
			ch, ok := rawCh.([]any)
			if !ok || len(ch) != 0 {
				return false
			}
		}
		return true

	case "text", "bold", "italic", "underline", "code", "list-item":
		_, hasChildren := obj["children"].([]any)
		return hasChildren

	default:
		return false
	}
}

func isValidIconElement(obj map[string]any) bool {
	typ, ok := obj["type"].(string)
	if !ok || typ != "icon" {
		return false
	}
	props, ok := obj["props"].(map[string]any)
	if !ok {
		return false
	}
	name, ok := props["name"].(string)
	if !ok {
		return false
	}
	if _, valid := validUiTreeIconNames[name]; !valid {
		return false
	}
	if rawCh, exists := obj["children"]; exists {
		ch, ok := rawCh.([]any)
		if !ok || len(ch) != 0 {
			return false
		}
	}
	return true
}

func isValidBadgeChildren(children []any) bool {
	switch len(children) {
	case 1:
		if _, isStr := children[0].(string); isStr {
			return true
		}
		if obj, isObj := children[0].(map[string]any); isObj {
			return isValidIconElement(obj)
		}
		return false
	case 2:
		_, s0 := children[0].(string)
		_, s1 := children[1].(string)
		o0, isO0 := children[0].(map[string]any)
		o1, isO1 := children[1].(map[string]any)
		if s0 && isO1 && isValidIconElement(o1) {
			return true
		}
		if isO0 && isValidIconElement(o0) && s1 {
			return true
		}
		return false
	default:
		return false
	}
}

func isNonNegJSSafeInt(v any) bool {
	num, ok := v.(json.Number)
	if !ok {
		return false
	}
	raw := num.String()
	// Pre-check huge exponents before big.Rat allocation to prevent CPU/memory DoS
	// on inputs such as 1e10000000 while still allowing zero significands like 0e100.
	if idx := strings.IndexAny(raw, "eE"); idx >= 0 {
		mantissa := raw[:idx]
		expStr := raw[idx+1:]
		nonZeroMantissa := false
		for i := 0; i < len(mantissa); i++ {
			if mantissa[i] >= '1' && mantissa[i] <= '9' {
				nonZeroMantissa = true
				break
			}
		}
		if nonZeroMantissa {
			expVal, err := strconv.Atoi(expStr)
			if err != nil || expVal < -30 || expVal > 30 {
				return false
			}
		}
	}
	r, ok := new(big.Rat).SetString(raw)
	if !ok || !r.IsInt() {
		return false
	}
	n := r.Num()
	if n.Sign() < 0 || !n.IsInt64() {
		return false
	}
	return n.Int64() <= maxJSSafeInt
}

func isValidLinkHref(href string) bool {
	if href == "" || len(href) > maxLinkHrefBytes {
		return false
	}
	for _, r := range href {
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) {
			return false
		}
	}
	u, err := url.Parse(href)
	if err != nil {
		return false
	}
	if !strings.EqualFold(u.Scheme, "http") && !strings.EqualFold(u.Scheme, "https") {
		return false
	}
	return u.Host != "" && u.Hostname() != ""
}
