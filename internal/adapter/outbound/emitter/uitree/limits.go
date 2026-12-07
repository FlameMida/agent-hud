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
	prerelease := ""
	if idx := strings.IndexByte(v, '-'); idx >= 0 {
		prerelease = v[idx+1:]
		v = v[:idx]
	}
	if idx := strings.IndexByte(v, '+'); idx >= 0 {
		v = v[:idx]
	}
	parts := strings.Split(v, ".")
	if len(parts) != 3 {
		return false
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

	// 1. Prune trailing children/rows so node count stays <= MaxNodes - 4 (leaving room for ellipsis).
	pruneExcessNodes(root, MaxNodes-4, ellipsis)
	if raw, ok := tryMarshalWithinLimits(root); ok {
		return raw, nil
	}

	// 2. Cap total leaf UTF-8 bytes to MaxLeafUTF8Bytes - 64.
	capLeafBytes(root, MaxLeafUTF8Bytes-64, ellipsis)
	if raw, ok := tryMarshalWithinLimits(root); ok {
		return raw, nil
	}

	// 3. Iteratively drop trailing children from the deepest/last rows until JSON fits <= MaxJSONBytes.
	for attempt := 0; attempt < 128; attempt++ {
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
	if sub, ok := last.(*element); ok && len(sub.Children) > 1 {
		if dropLastLeafOrRow(sub) {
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
	if el.Type == "row" {
		el.Children = append(el.Children, ellipsis)
		return
	}
	if el.Type == "col" && len(el.Children) > 0 {
		if lastRow, ok := el.Children[len(el.Children)-1].(*element); ok && lastRow.Type == "row" {
			lastRow.Children = append(lastRow.Children, ellipsis)
			return
		}
	}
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
