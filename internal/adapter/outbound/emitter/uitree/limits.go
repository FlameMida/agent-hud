package uitree

import (
	"bytes"
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/rivo/uniseg"

	"github.com/FlameMida/agent-hud/internal/domain/layout"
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

// enforceLimits guarantees the marshaled UiTree satisfies all four Codex hard limits
// while preserving container roles (zero orphan separators), grapheme boundaries, and
// width-aware ellipsis placement (final surviving row width <= effWidth when effWidth > 0).
func enforceLimits(root *element, ellipsis string, effWidth int) ([]byte, error) {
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

	// 1. Role-aware node pruning when node count exceeds MaxNodes.
	nodes, _, _ := measureElement(root)
	if nodes > MaxNodes {
		pruneExcessNodes(root, MaxNodes, ellipsis, effWidth)
		if raw, ok := tryMarshalWithinLimits(root); ok {
			return raw, nil
		}
	}

	// 2. Grapheme-safe leaf byte cap when leaf UTF-8 exceeds MaxLeafUTF8Bytes.
	_, _, leafBytes := measureElement(root)
	if leafBytes > MaxLeafUTF8Bytes {
		capLeafBytes(root, MaxLeafUTF8Bytes-64, ellipsis)
		stripOrphanSeparators(root)
		if raw, ok := tryMarshalWithinLimits(root); ok {
			return raw, nil
		}
	}

	// 3. Iteratively drop trailing whole segments/rows (stripping adjacent separators) until JSON <= MaxJSONBytes.
	dropped := false
	for attempt := 0; attempt < MaxNodes*2; attempt++ {
		if !dropLastLeafOrRow(root) {
			break
		}
		dropped = true
		stripOrphanSeparators(root)
		if raw, ok := tryMarshalWithinLimits(root); ok {
			if dropped {
				applyWidthAwareEllipsis(root, ellipsis, effWidth)
				if rawEll, okEll := tryMarshalWithinLimits(root); okEll {
					return rawEll, nil
				}
			}
			return raw, nil
		}
	}

	// 4. Ultimate failsafe: flatten to a single grapheme-truncated plain string (1 node, depth 0).
	flat := strings.TrimSpace(flattenText(root))
	if flat == "" {
		return []byte("null"), nil
	}
	flat = truncateUTF8Bytes(flat, 4096, ellipsis)
	if effWidth > 0 {
		flat = layout.TruncateVisible(flat, effWidth, ellipsis)
	}
	raw, err := json.Marshal(flat)
	if err != nil {
		return []byte("null"), nil
	}
	return raw, nil
}

func tryMarshalWithinLimits(root *element) ([]byte, bool) {
	if root == nil || len(root.Children) == 0 {
		return nil, false
	}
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

func pruneExcessNodes(root *element, maxNodes int, ellipsis string, effWidth int) {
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
		// Keep atomic units (segment / bar / separator) whole whenever possible.
		if el.Role == roleSegment || el.Role == roleBar || el.Role == roleSeparator {
			subNodes, _, _ := measureElement(el)
			if used+subNodes <= maxNodes {
				used += subNodes
				return el
			}
			// If this is a separator, never keep partial separator.
			if el.Role == roleSeparator {
				truncated = true
				return nil
			}
			// If we already kept something else, drop this whole segment cleanly.
			if used > 2 {
				truncated = true
				return nil
			}
		}

		// Need room for this element plus at least 1 child.
		if used+2 > maxNodes {
			truncated = true
			return nil
		}
		used++
		var kept []uiChild
		for i := 0; i < len(el.Children); i++ {
			c := el.Children[i]
			// Inside a roleSide container, check separator + following segment together so we never leave an orphan separator.
			if el.Role == roleSide && c.elem != nil && c.elem.Role == roleSeparator {
				if i+1 < len(el.Children) && el.Children[i+1].elem != nil {
					sepNodes, _, _ := measureElement(c.elem)
					nextNodes, _, _ := measureElement(el.Children[i+1].elem)
					if used+sepNodes+nextNodes > maxNodes {
						truncated = true
						break
					}
				} else {
					truncated = true
					break
				}
			}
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

		if el.Role == roleSide {
			kept = trimTrailingSeparators(kept)
		}
		if len(kept) == 0 {
			used--
			return nil
		}
		el.Children = kept
		return el
	}

	if res := keepElem(root); res != nil && truncated {
		stripOrphanSeparators(root)
		applyWidthAwareEllipsis(root, ellipsis, effWidth)
	}
}

func trimTrailingSeparators(kids []uiChild) []uiChild {
	for len(kids) > 0 {
		last := kids[len(kids)-1]
		if last.elem != nil && last.elem.Role == roleSeparator {
			kids = kids[:len(kids)-1]
			continue
		}
		break
	}
	for len(kids) > 0 {
		first := kids[0]
		if first.elem != nil && first.elem.Role == roleSeparator {
			kids = kids[1:]
			continue
		}
		break
	}
	return kids
}

func stripOrphanSeparators(el *element) {
	if el == nil {
		return
	}
	for i := range el.Children {
		if el.Children[i].elem != nil {
			stripOrphanSeparators(el.Children[i].elem)
		}
	}
	// Prune any child elements that became empty.
	var nonEmpty []uiChild
	for _, c := range el.Children {
		if c.elem != nil && len(c.elem.Children) == 0 {
			continue
		}
		nonEmpty = append(nonEmpty, c)
	}
	if el.Role == roleSide {
		nonEmpty = trimTrailingSeparators(nonEmpty)
	}
	el.Children = nonEmpty
}

// applyWidthAwareEllipsis places ellipsis on the true last surviving row while keeping
// that row's logical column width strictly <= effWidth (when effWidth > 0) and truncating
// strictly on Unicode grapheme boundaries so Emoji/ZWJ clusters are never torn.
func applyWidthAwareEllipsis(root *element, ellipsis string, effWidth int) {
	if root == nil {
		return
	}
	targetRow := findLastSurvivingRow(root)
	if targetRow == nil {
		return
	}
	ellW := layout.MeasureVisibleWidth(ellipsis)

	for attempt := 0; attempt < 32; attempt++ {
		lastLeaf := findLastTextLeaf(targetRow)
		if lastLeaf == nil {
			return
		}
		if strings.HasSuffix(*lastLeaf, ellipsis) {
			if effWidth <= 0 || logicalElemWidth(targetRow) <= effWidth {
				return
			}
		}

		curRowW := logicalElemWidth(targetRow)
		if effWidth <= 0 || curRowW+ellW <= effWidth {
			*lastLeaf = *lastLeaf + ellipsis
			return
		}

		leafW := layout.MeasureVisibleWidth(*lastLeaf)
		otherW := curRowW - leafW
		availForLeaf := effWidth - otherW
		if availForLeaf >= ellW {
			prefixBudget := availForLeaf - ellW
			prefix := truncateGraphemesByWidth(*lastLeaf, prefixBudget)
			*lastLeaf = prefix + ellipsis
			return
		}

		// Preceding segments already consume >= effWidth - ellW; drop the trailing segment + separator and retry.
		if !dropLastLeafOrRow(targetRow) {
			// Only one surviving element/segment left (possibly a multi-run roleSegment/roleBar whose
			// preceding runs already exceed effWidth - ellW): flatten into a single text node and
			// hard-fit strictly to effWidth so the row width invariant holds unconditionally.
			flatText := collectPlainText(targetRow)
			var fitted string
			if effWidth >= ellW {
				prefix := truncateGraphemesByWidth(flatText, effWidth-ellW)
				fitted = prefix + ellipsis
			} else {
				fitted = layout.TruncateVisible(flatText, effWidth, ellipsis)
			}
			tp := firstTextProps(targetRow)
			targetRow.Children = []uiChild{{elem: &element{
				Type:      "text",
				Role:      roleGeneric,
				TextProps: tp,
				Children:  []uiChild{{text: fitted}},
			}}}
			return
		}
		stripOrphanSeparators(targetRow)
	}
}

func collectPlainText(el *element) string {
	if el == nil {
		return ""
	}
	var sb strings.Builder
	var walk func(e *element)
	walk = func(e *element) {
		if e == nil {
			return
		}
		gap := 0
		if e.Type == "row" && e.RowProps != nil && e.RowProps.Gap > 0 {
			gap = e.RowProps.Gap
		}
		emitted := 0
		for _, ch := range e.Children {
			if ch.elem != nil {
				if emitted > 0 && gap > 0 {
					sb.WriteString(strings.Repeat(" ", gap))
				}
				walk(ch.elem)
				emitted++
			} else if ch.text != "" {
				if emitted > 0 && gap > 0 {
					sb.WriteString(strings.Repeat(" ", gap))
				}
				sb.WriteString(ch.text)
				emitted++
			}
		}
	}
	walk(el)
	return sb.String()
}

func firstTextProps(el *element) *textProps {
	if el == nil {
		return nil
	}
	if el.Type == "text" {
		if el.TextProps == nil {
			return nil
		}
		cp := *el.TextProps
		return &cp
	}
	for _, ch := range el.Children {
		if ch.elem != nil {
			if p := firstTextProps(ch.elem); p != nil {
				return p
			}
		}
	}
	return nil
}

func findLastSurvivingRow(root *element) *element {
	if root == nil {
		return nil
	}
	if root.Role == roleRoot || root.Type == "col" {
		for i := len(root.Children) - 1; i >= 0; i-- {
			if sub := root.Children[i].elem; sub != nil && len(sub.Children) > 0 {
				return sub
			}
		}
		return nil
	}
	return root
}

func findLastTextLeaf(el *element) *string {
	if el == nil {
		return nil
	}
	for i := len(el.Children) - 1; i >= 0; i-- {
		if el.Children[i].elem != nil {
			if p := findLastTextLeaf(el.Children[i].elem); p != nil {
				return p
			}
		} else {
			return &el.Children[i].text
		}
	}
	return nil
}

func logicalElemWidth(el *element) int {
	if el == nil {
		return 0
	}
	switch el.Type {
	case "row":
		gap := 0
		if el.RowProps != nil {
			gap = el.RowProps.Gap
		}
		total := 0
		for i, c := range el.Children {
			if i > 0 {
				total += gap
			}
			if c.elem != nil {
				total += logicalElemWidth(c.elem)
			} else {
				total += layout.MeasureVisibleWidth(c.text)
			}
		}
		return total
	case "col":
		best := 0
		for _, c := range el.Children {
			w := 0
			if c.elem != nil {
				w = logicalElemWidth(c.elem)
			} else {
				w = layout.MeasureVisibleWidth(c.text)
			}
			if w > best {
				best = w
			}
		}
		return best
	default:
		var sb strings.Builder
		var collect func(*element)
		collect = func(n *element) {
			for _, c := range n.Children {
				if c.elem != nil {
					collect(c.elem)
				} else {
					sb.WriteString(c.text)
				}
			}
		}
		collect(el)
		return layout.MeasureVisibleWidth(sb.String())
	}
}

func truncateGraphemesByWidth(s string, maxCols int) string {
	if maxCols <= 0 || s == "" {
		return ""
	}
	g := uniseg.NewGraphemes(s)
	var b strings.Builder
	w := 0
	for g.Next() {
		cw := g.Width()
		if w+cw > maxCols {
			break
		}
		b.WriteString(g.Str())
		w += cw
	}
	return b.String()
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
		if el.Role == roleSide {
			kept = trimTrailingSeparators(kept)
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
	// Descend into structural containers (root/row/side) to drop whole trailing segments rather than collapsing the tree.
	if sub := last.elem; sub != nil && (sub.Type == "col" || (sub.Type == "row" && sub.Role != roleSegment && sub.Role != roleBar)) && len(sub.Children) > 0 {
		if dropLastLeafOrRow(sub) {
			if len(sub.Children) == 0 {
				el.Children = el.Children[:len(el.Children)-1]
				if el.Role == roleSide {
					el.Children = trimTrailingSeparators(el.Children)
				}
			}
			return true
		}
	}
	if len(el.Children) > 1 {
		el.Children = el.Children[:len(el.Children)-1]
		if el.Role == roleSide {
			el.Children = trimTrailingSeparators(el.Children)
		}
		return true
	}
	return false
}

func flattenText(root *element) string {
	var b strings.Builder
	var walk func(*element)
	walk = func(el *element) {
		if el == nil {
			return
		}
		for i, c := range el.Children {
			if i > 0 && (el.Type == "col" || (el.Type == "row" && el.RowProps != nil && el.RowProps.Gap > 0)) {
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

// truncateUTF8Bytes truncates s to at most maxBytes UTF-8 bytes strictly on Unicode grapheme
// boundaries (never tearing multi-rune Emoji/ZWJ clusters).
func truncateUTF8Bytes(s string, maxBytes int, ellipsis string) string {
	if maxBytes <= 0 {
		return ""
	}
	if len(s) <= maxBytes {
		return s
	}
	if maxBytes <= len(ellipsis) {
		return truncateGraphemesByBytes(s, maxBytes)
	}
	return truncateGraphemesByBytes(s, maxBytes-len(ellipsis)) + ellipsis
}

func truncateGraphemesByBytes(s string, maxBytes int) string {
	if maxBytes <= 0 || s == "" {
		return ""
	}
	if len(s) <= maxBytes {
		return s
	}
	g := uniseg.NewGraphemes(s)
	var b strings.Builder
	for g.Next() {
		cluster := g.Str()
		if b.Len()+len(cluster) > maxBytes {
			break
		}
		b.WriteString(cluster)
	}
	return b.String()
}
