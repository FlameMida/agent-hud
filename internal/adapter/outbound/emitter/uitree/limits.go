package uitree

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Hard ceilings enforced by Codex CLI statusline UiTree parser.
const (
	MaxJSONBytes     = 65536
	MaxNodes         = 256
	MaxDepth         = 16
	MaxLeafUTF8Bytes = 16384
	MaxLinkHrefBytes = 8192
)

// TreeStats reports measured Codex UiTree structural metrics.
type TreeStats struct {
	JSONBytes     int
	NonNullNodes  int
	MaxDepth      int
	LeafUTF8Bytes int
}

// SupportsCol reports whether the Codex CLI version supports the "col" vertical stack element.
// Codex introduced "col" in 0.174.0 release; older versions and 0.174.0 pre-releases reject it.
func SupportsCol(version string) bool {
	v := strings.TrimSpace(version)
	v = strings.TrimPrefix(v, "v")
	if v == "" {
		return false
	}
	// Strip SemVer build metadata FIRST so hyphens inside +build-1 are not mistaken for pre-release.
	if idx := strings.IndexByte(v, '+'); idx >= 0 {
		if idx+1 >= len(v) {
			return false
		}
		v = v[:idx]
	}
	prerelease := ""
	if idx := strings.IndexByte(v, '-'); idx >= 0 {
		prerelease = v[idx+1:]
		if prerelease == "" {
			return false
		}
		v = v[:idx]
	}
	parts := strings.Split(v, ".")
	if len(parts) != 3 {
		return false
	}
	for _, p := range parts {
		if !isASCIIDigits(p) {
			return false
		}
	}
	major, err1 := strconv.Atoi(parts[0])
	minor, err2 := strconv.Atoi(parts[1])
	patch, err3 := strconv.Atoi(parts[2])
	if err1 != nil || err2 != nil || err3 != nil || major < 0 || minor < 0 || patch < 0 {
		return false
	}
	if major > 0 {
		return true
	}
	if minor > 174 {
		return true
	}
	if minor == 174 {
		if patch > 0 {
			return true
		}
		return prerelease == ""
	}
	return false
}

func isASCIIDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// MeasureTree parses a serialized UiTree JSON payload and measures Codex hard-ceiling metrics.
func MeasureTree(rawJSON []byte) (TreeStats, error) {
	var root any
	if err := json.Unmarshal(rawJSON, &root); err != nil {
		return TreeStats{}, fmt.Errorf("invalid UiTree JSON: %w", err)
	}
	stats := TreeStats{JSONBytes: len(rawJSON)}
	if root == nil {
		return stats, nil
	}
	walkAny(root, 0, &stats)
	return stats, nil
}

func walkAny(v any, depth int, stats *TreeStats) {
	if v == nil {
		return
	}
	stats.NonNullNodes++
	if depth > stats.MaxDepth {
		stats.MaxDepth = depth
	}
	switch n := v.(type) {
	case string:
		stats.LeafUTF8Bytes += len(n)
	case map[string]any:
		if kids, ok := n["children"].([]any); ok {
			for _, k := range kids {
				walkAny(k, depth+1, stats)
			}
		}
	}
}

func measureElement(el *element) (nodes int, maxDepth int, leafBytes int) {
	if el == nil {
		return 0, 0, 0
	}
	walkElement(el, 0, &nodes, &maxDepth, &leafBytes)
	return nodes, maxDepth, leafBytes
}

func walkElement(v any, depth int, nodes, maxDepth, leafBytes *int) {
	if v == nil {
		return
	}
	*nodes++
	if depth > *maxDepth {
		*maxDepth = depth
	}
	switch n := v.(type) {
	case string:
		*leafBytes += len(n)
	case *element:
		if n == nil {
			return
		}
		for _, child := range n.Children {
			walkElement(child, depth+1, nodes, maxDepth, leafBytes)
		}
	}
}

// enforceLimits guarantees the marshaled UiTree satisfies all four Codex hard limits.
func enforceLimits(root *element, ellipsis string) ([]byte, error) {
	if root == nil {
		return []byte("null"), nil
	}
	if ellipsis == "" {
		ellipsis = "…"
	}

	// Fast path: marshal and verify all 4 bounds.
	if raw, ok := tryMarshalWithinLimits(root); ok {
		return raw, nil
	}

	// 1. Only prune nodes when node count actually exceeds MaxNodes.
	nodes, _, leafBytes := measureElement(root)
	if nodes > MaxNodes {
		pruneExcessNodes(root, MaxNodes-4, ellipsis)
		if raw, ok := tryMarshalWithinLimits(root); ok {
			return raw, nil
		}
	}

	// 2. Only cap leaf bytes when leaf UTF-8 actually exceeds MaxLeafUTF8Bytes.
	_, _, leafBytes = measureElement(root)
	if leafBytes > MaxLeafUTF8Bytes {
		capLeafBytes(root, MaxLeafUTF8Bytes-64, ellipsis)
		if raw, ok := tryMarshalWithinLimits(root); ok {
			return raw, nil
		}
	}

	// 3. Iteratively drop trailing children (penetrating single-child wrapper containers) until JSON fits <= MaxJSONBytes.
	for attempt := 0; attempt < MaxNodes*2; attempt++ {
		if !dropLastLeafOrRow(root) {
			break
		}
		if raw, ok := tryMarshalWithinLimits(root); ok {
			return raw, nil
		}
	}

	// 4. Ultimate failsafe: flatten to a single truncated plain string (1 node, depth 0).
	flat := strings.TrimSpace(flattenText(root))
	if flat == "" {
		return []byte("null"), nil
	}
	flat = truncateUTF8Bytes(flat, 4096, ellipsis)
	raw, err := json.Marshal(flat)
	if err != nil {
		return []byte("null"), nil
	}
	return raw, nil
}

func tryMarshalWithinLimits(root *element) ([]byte, bool) {
	nodes, depth, leafBytes := measureElement(root)
	if nodes > MaxNodes || depth > MaxDepth || leafBytes > MaxLeafUTF8Bytes {
		return nil, false
	}
	raw, err := json.Marshal(root)
	if err != nil || len(raw) > MaxJSONBytes {
		return nil, false
	}
	return raw, true
}

func pruneExcessNodes(root *element, maxNodes int, ellipsis string) {
	if maxNodes < 4 {
		maxNodes = 4
	}
	used := 0
	truncated := false
	var keep func(v any) any
	keep = func(v any) any {
		if v == nil {
			return nil
		}
		switch n := v.(type) {
		case string:
			if used+1 > maxNodes {
				truncated = true
				return nil
			}
			used++
			return n
		case *element:
			if n == nil {
				return nil
			}
			// Need room for this element plus at least 1 child.
			if used+2 > maxNodes {
				truncated = true
				return nil
			}
			used++
			var kept []any
			for _, c := range n.Children {
				if kc := keep(c); kc != nil {
					kept = append(kept, kc)
				} else if truncated {
					break
				}
			}
			if len(kept) == 0 {
				used--
				return nil
			}
			n.Children = kept
			return n
		default:
			return nil
		}
	}

	if res := keep(root); res != nil && truncated {
		if used+1 <= MaxNodes {
			appendEllipsis(root, ellipsis)
		}
	}
}

func capLeafBytes(root *element, budget int, ellipsis string) {
	rem := budget
	truncated := false
	var walk func(v any) any
	walk = func(v any) any {
		if v == nil {
			return nil
		}
		switch n := v.(type) {
		case string:
			if rem <= 0 {
				truncated = true
				return nil
			}
			if len(n) <= rem {
				rem -= len(n)
				return n
			}
			cut := truncateUTF8Bytes(n, rem, ellipsis)
			rem = 0
			truncated = true
			if cut == "" {
				return nil
			}
			return cut
		case *element:
			if n == nil {
				return nil
			}
			var kept []any
			for _, c := range n.Children {
				if kc := walk(c); kc != nil {
					kept = append(kept, kc)
				}
				if truncated && rem <= 0 {
					break
				}
			}
			if len(kept) == 0 {
				return nil
			}
			n.Children = kept
			return n
		default:
			return nil
		}
	}
	walk(root)
}

func dropLastLeafOrRow(el *element) bool {
	if el == nil || len(el.Children) == 0 {
		return false
	}
	last := el.Children[len(el.Children)-1]
	// Descend into container children even when len(sub.Children) == 1 (e.g. col -> [row0] -> [leftRow])
	// so large link lists inside nested rows are trimmed instead of collapsing the whole tree to plain text.
	if sub, ok := last.(*element); ok && (sub.Type == "col" || sub.Type == "row") && len(sub.Children) > 0 {
		if dropLastLeafOrRow(sub) {
			if len(sub.Children) == 0 {
				el.Children = el.Children[:len(el.Children)-1]
			}
			return true
		}
	}
	if len(el.Children) > 1 {
		el.Children = el.Children[:len(el.Children)-1]
		return true
	}
	return false
}

func appendEllipsis(el *element, ellipsis string) {
	if el == nil {
		return
	}
	target := findEllipsisRow(el)
	if target != nil {
		target.Children = append(target.Children, ellipsis)
	}
}

// findEllipsisRow locates the deepest trailing content row (without justify="between" or outer multi-row gap)
// so appending an ellipsis never breaks two-column alignment or inserts bogus gaps.
func findEllipsisRow(el *element) *element {
	if el == nil {
		return nil
	}
	if el.Type == "col" {
		for i := len(el.Children) - 1; i >= 0; i-- {
			if sub, ok := el.Children[i].(*element); ok {
				if found := findEllipsisRow(sub); found != nil {
					return found
				}
			}
		}
		return nil
	}
	if el.Type == "row" {
		rp, _ := el.Props.(*rowProps)
		// If this row wraps child rows (justify="between" or legacy multi-row gap > 0), descend into the last child row.
		if rp != nil && (rp.Justify != "" || rp.Gap > 0) {
			for i := len(el.Children) - 1; i >= 0; i-- {
				if sub, ok := el.Children[i].(*element); ok && sub.Type == "row" {
					if found := findEllipsisRow(sub); found != nil {
						return found
					}
				}
			}
		}
		return el
	}
	return nil
}

func flattenText(v any) string {
	var b strings.Builder
	var walk func(any)
	walk = func(node any) {
		switch n := node.(type) {
		case string:
			b.WriteString(n)
		case *element:
			if n == nil {
				return
			}
			for i, c := range n.Children {
				if i > 0 && (n.Type == "col" || n.Type == "row") {
					if b.Len() > 0 && !strings.HasSuffix(b.String(), " ") {
						b.WriteByte(' ')
					}
				}
				walk(c)
			}
		}
	}
	walk(v)
	return b.String()
}

func truncateUTF8Bytes(s string, maxBytes int, ellipsis string) string {
	if maxBytes <= 0 {
		return ""
	}
	if len(s) <= maxBytes {
		return s
	}
	if maxBytes <= len(ellipsis) {
		return truncateRawUTF8(s, maxBytes)
	}
	return truncateRawUTF8(s, maxBytes-len(ellipsis)) + ellipsis
}

func truncateRawUTF8(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	cut := 0
	for i := 0; i < len(s); {
		_, size := utf8.DecodeRuneInString(s[i:])
		if i+size > maxBytes {
			break
		}
		i += size
		cut = i
	}
	return s[:cut]
}
