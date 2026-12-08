package uitree

import (
	"bytes"
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"fmt"
	"io"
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

// MeasureTree parses a serialized UiTree JSON payload and measures Codex hard-ceiling metrics
// using a zero-allocation streaming jsontext.Decoder.
func MeasureTree(rawJSON []byte) (TreeStats, error) {
	dec := jsontext.NewDecoder(bytes.NewReader(rawJSON))
	stats := TreeStats{JSONBytes: len(rawJSON)}
	if err := measureJSONValue(dec, 0, &stats); err != nil {
		return TreeStats{}, fmt.Errorf("invalid UiTree JSON: %w", err)
	}
	if _, err := dec.ReadToken(); err != io.EOF {
		return TreeStats{}, fmt.Errorf("invalid UiTree JSON: trailing data")
	}
	return stats, nil
}

func measureJSONValue(dec *jsontext.Decoder, depth int, stats *TreeStats) error {
	kind := dec.PeekKind()
	switch kind {
	case 'n':
		_, err := dec.ReadToken()
		return err
	case '"':
		tok, err := dec.ReadToken()
		if err != nil {
			return err
		}
		stats.NonNullNodes++
		if depth > stats.MaxDepth {
			stats.MaxDepth = depth
		}
		stats.LeafUTF8Bytes += len(tok.String())
		return nil
	case '{':
		if _, err := dec.ReadToken(); err != nil {
			return err
		}
		stats.NonNullNodes++
		if depth > stats.MaxDepth {
			stats.MaxDepth = depth
		}
		for dec.PeekKind() != '}' {
			kTok, err := dec.ReadToken()
			if err != nil {
				return err
			}
			if kTok.String() == "children" && dec.PeekKind() == '[' {
				if _, err := dec.ReadToken(); err != nil {
					return err
				}
				for dec.PeekKind() != ']' {
					if err := measureJSONValue(dec, depth+1, stats); err != nil {
						return err
					}
				}
				if _, err := dec.ReadToken(); err != nil {
					return err
				}
				continue
			}
			if err := dec.SkipValue(); err != nil {
				return err
			}
		}
		_, err := dec.ReadToken()
		return err
	default:
		if err := dec.SkipValue(); err != nil {
			return err
		}
		stats.NonNullNodes++
		if depth > stats.MaxDepth {
			stats.MaxDepth = depth
		}
		return nil
	}
}

func measureElement(el *element) (nodes int, maxDepth int, leafBytes int) {
	if el == nil {
		return 0, 0, 0
	}
	walkElement(el, 0, &nodes, &maxDepth, &leafBytes)
	return nodes, maxDepth, leafBytes
}

func walkElement(el *element, depth int, nodes, maxDepth, leafBytes *int) {
	if el == nil {
		return
	}
	*nodes++
	if depth > *maxDepth {
		*maxDepth = depth
	}
	for _, child := range el.Children {
		if child.elem != nil {
			walkElement(child.elem, depth+1, nodes, maxDepth, leafBytes)
		} else {
			*nodes++
			if depth+1 > *maxDepth {
				*maxDepth = depth + 1
			}
			*leafBytes += len(child.text)
		}
	}
}

func marshalElement(root *element, nodes, leafBytes int) ([]byte, error) {
	est := leafBytes*2 + nodes*48
	if est < 128 {
		est = 128
	}
	buf := bytes.NewBuffer(make([]byte, 0, est))
	enc := jsontext.NewEncoder(buf)
	if err := encodeElement(enc, root); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), nil
}

func encodeElement(enc *jsontext.Encoder, el *element) error {
	if err := enc.WriteToken(jsontext.BeginObject); err != nil {
		return err
	}
	if err := enc.WriteToken(jsontext.String("type")); err != nil {
		return err
	}
	if err := enc.WriteToken(jsontext.String(el.Type)); err != nil {
		return err
	}
	if el.RowProps != nil {
		if err := enc.WriteToken(jsontext.String("props")); err != nil {
			return err
		}
		if err := enc.WriteToken(jsontext.BeginObject); err != nil {
			return err
		}
		if err := enc.WriteToken(jsontext.String("gap")); err != nil {
			return err
		}
		if err := enc.WriteToken(jsontext.Int(int64(el.RowProps.Gap))); err != nil {
			return err
		}
		if el.RowProps.Wrap != "" {
			if err := enc.WriteToken(jsontext.String("wrap")); err != nil {
				return err
			}
			if err := enc.WriteToken(jsontext.String(el.RowProps.Wrap)); err != nil {
				return err
			}
		}
		if el.RowProps.Justify != "" {
			if err := enc.WriteToken(jsontext.String("justify")); err != nil {
				return err
			}
			if err := enc.WriteToken(jsontext.String(el.RowProps.Justify)); err != nil {
				return err
			}
		}
		if err := enc.WriteToken(jsontext.EndObject); err != nil {
			return err
		}
	} else if el.ColProps != nil {
		if err := enc.WriteToken(jsontext.String("props")); err != nil {
			return err
		}
		if err := enc.WriteToken(jsontext.BeginObject); err != nil {
			return err
		}
		if err := enc.WriteToken(jsontext.String("gap")); err != nil {
			return err
		}
		if err := enc.WriteToken(jsontext.Int(int64(el.ColProps.Gap))); err != nil {
			return err
		}
		if err := enc.WriteToken(jsontext.EndObject); err != nil {
			return err
		}
	} else if el.TextProps != nil {
		if err := enc.WriteToken(jsontext.String("props")); err != nil {
			return err
		}
		if err := enc.WriteToken(jsontext.BeginObject); err != nil {
			return err
		}
		if el.TextProps.Color != "" {
			if err := enc.WriteToken(jsontext.String("color")); err != nil {
				return err
			}
			if err := enc.WriteToken(jsontext.String(el.TextProps.Color)); err != nil {
				return err
			}
		}
		if el.TextProps.Weight != "" {
			if err := enc.WriteToken(jsontext.String("weight")); err != nil {
				return err
			}
			if err := enc.WriteToken(jsontext.String(el.TextProps.Weight)); err != nil {
				return err
			}
		}
		if err := enc.WriteToken(jsontext.EndObject); err != nil {
			return err
		}
	} else if el.LinkProps != nil {
		if err := enc.WriteToken(jsontext.String("props")); err != nil {
			return err
		}
		if err := enc.WriteToken(jsontext.BeginObject); err != nil {
			return err
		}
		if err := enc.WriteToken(jsontext.String("href")); err != nil {
			return err
		}
		if err := enc.WriteToken(jsontext.String(el.LinkProps.Href)); err != nil {
			return err
		}
		if err := enc.WriteToken(jsontext.EndObject); err != nil {
			return err
		}
	}
	if err := enc.WriteToken(jsontext.String("children")); err != nil {
		return err
	}
	if err := enc.WriteToken(jsontext.BeginArray); err != nil {
		return err
	}
	for _, c := range el.Children {
		if c.elem != nil {
			if err := encodeElement(enc, c.elem); err != nil {
				return err
			}
		} else {
			if err := enc.WriteToken(jsontext.String(c.text)); err != nil {
				return err
			}
		}
	}
	if err := enc.WriteToken(jsontext.EndArray); err != nil {
		return err
	}
	return enc.WriteToken(jsontext.EndObject)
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
	raw, err := marshalElement(root, nodes, leafBytes)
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
	var keepElem func(el *element) *element
	keepElem = func(el *element) *element {
		if el == nil {
			return nil
		}
		// Need room for this element plus at least 1 child.
		if used+2 > maxNodes {
			truncated = true
			return nil
		}
		used++
		var kept []uiChild
		for _, c := range el.Children {
			if c.elem != nil {
				if ke := keepElem(c.elem); ke != nil {
					kept = append(kept, uiChild{elem: ke})
				} else if truncated {
					break
				}
			} else {
				if used+1 > maxNodes {
					truncated = true
					break
				}
				used++
				kept = append(kept, c)
			}
		}
		if len(kept) == 0 {
			used--
			return nil
		}
		el.Children = kept
		return el
	}

	if res := keepElem(root); res != nil && truncated {
		if used+1 <= MaxNodes {
			appendEllipsis(root, ellipsis)
		}
	}
}

func capLeafBytes(root *element, budget int, ellipsis string) {
	rem := budget
	truncated := false
	var walk func(el *element) *element
	walk = func(el *element) *element {
		if el == nil {
			return nil
		}
		var kept []uiChild
		for _, c := range el.Children {
			if c.elem != nil {
				if ke := walk(c.elem); ke != nil {
					kept = append(kept, uiChild{elem: ke})
				}
			} else {
				if rem <= 0 {
					truncated = true
				} else if len(c.text) <= rem {
					rem -= len(c.text)
					kept = append(kept, c)
				} else {
					cut := truncateUTF8Bytes(c.text, rem, ellipsis)
					rem = 0
					truncated = true
					if cut != "" {
						kept = append(kept, uiChild{text: cut})
					}
				}
			}
			if truncated && rem <= 0 {
				break
			}
		}
		if len(kept) == 0 {
			return nil
		}
		el.Children = kept
		return el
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
	if sub := last.elem; sub != nil && (sub.Type == "col" || sub.Type == "row") && len(sub.Children) > 0 {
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
		target.Children = append(target.Children, uiChild{text: ellipsis})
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
			if sub := el.Children[i].elem; sub != nil {
				if found := findEllipsisRow(sub); found != nil {
					return found
				}
			}
		}
		return nil
	}
	if el.Type == "row" {
		rp := el.RowProps
		// If this row wraps child rows (justify="between" or legacy multi-row gap > 0), descend into the last child row.
		if rp != nil && (rp.Justify != "" || rp.Gap > 0) {
			for i := len(el.Children) - 1; i >= 0; i-- {
				if sub := el.Children[i].elem; sub != nil && sub.Type == "row" {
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

func flattenText(root *element) string {
	var b strings.Builder
	var walk func(*element)
	walk = func(el *element) {
		if el == nil {
			return
		}
		for i, c := range el.Children {
			if i > 0 && (el.Type == "col" || el.Type == "row") {
				if b.Len() > 0 && !strings.HasSuffix(b.String(), " ") {
					b.WriteByte(' ')
				}
			}
			if c.elem != nil {
				walk(c.elem)
			} else {
				b.WriteString(c.text)
			}
		}
	}
	walk(root)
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
