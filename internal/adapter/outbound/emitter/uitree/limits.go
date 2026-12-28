package uitree

import (
	"bytes"
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"fmt"
	"io"
	"slices"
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

	// 3. Iteratively drop lowest-priority whole segments/rows (stripping adjacent separators) until JSON <= MaxJSONBytes.
	dropped := false
	var lastModifiedRow *element
	for attempt := 0; attempt < MaxNodes*4; attempt++ {
		okDrop, modRow := dropLowestPriorityUnit(root)
		if !okDrop {
			break
		}
		dropped = true
		if modRow != nil {
			lastModifiedRow = modRow
		}
		stripOrphanSeparators(root)
		if raw, ok := tryMarshalWithinLimits(root); ok {
			if dropped {
				applyWidthAwareEllipsisTarget(root, lastModifiedRow, ellipsis, effWidth)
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
	truncated := false
	var lastModifiedRow *element

	// Priority-aware iterative pruning: drop lowest-priority segments/rows first so high-priority
	// identity and bottom rows (mcp/sandbox/speed) survive intact.
	for attempt := 0; attempt < 4096; attempt++ {
		nodes, _, _ := measureElement(root)
		if nodes <= maxNodes {
			break
		}
		okDrop, modRow := dropLowestPriorityUnit(root)
		if !okDrop {
			break
		}
		truncated = true
		if modRow != nil {
			lastModifiedRow = modRow
		}
		stripOrphanSeparators(root)
	}

	// Structural fallback if a single surviving atomic unit still exceeds maxNodes.
	if nodes, _, _ := measureElement(root); nodes > maxNodes {
		if pruneExcessNodesStructuralFallback(root, maxNodes) {
			truncated = true
		}
		stripOrphanSeparators(root)
	}

	if truncated {
		applyWidthAwareEllipsisTarget(root, lastModifiedRow, ellipsis, effWidth)
	}
}

func pruneExcessNodesStructuralFallback(root *element, maxNodes int) bool {
	used := 0
	truncated := false

	var keepElem func(el *element) *element
	keepElem = func(el *element) *element {
		if el == nil {
			return nil
		}
		if el.Role == roleSegment || el.Role == roleBar || el.Role == roleSeparator {
			subNodes, _, _ := measureElement(el)
			if used+subNodes <= maxNodes {
				used += subNodes
				return el
			}
			if el.Role == roleSeparator {
				truncated = true
				return nil
			}
			if used > 2 {
				truncated = true
				return nil
			}
		}

		if used+2 > maxNodes {
			truncated = true
			return nil
		}
		used++
		var kept []uiChild
		for i := 0; i < len(el.Children); i++ {
			c := el.Children[i]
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
			kept = cleanSideSeparators(kept)
		}
		if len(kept) == 0 {
			used--
			return nil
		}
		el.Children = kept
		return el
	}

	keepElem(root)
	return truncated
}

func cleanSideSeparators(kids []uiChild) []uiChild {
	// 1. Strip leading separators.
	for len(kids) > 0 && kids[0].elem != nil && kids[0].elem.Role == roleSeparator {
		kids = kids[1:]
	}
	// 2. Collapse consecutive separators (can arise after middle-segment priority pruning).
	out := make([]uiChild, 0, len(kids))
	prevSep := false
	for _, k := range kids {
		isSep := k.elem != nil && k.elem.Role == roleSeparator
		if isSep && prevSep {
			continue
		}
		out = append(out, k)
		prevSep = isSep
	}
	// 3. Strip trailing separators.
	for len(out) > 0 && out[len(out)-1].elem != nil && out[len(out)-1].elem.Role == roleSeparator {
		out = out[:len(out)-1]
	}
	return out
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
	// Prune empty string leaves and empty element subtrees.
	var nonEmpty []uiChild
	for _, c := range el.Children {
		if c.elem != nil {
			if len(c.elem.Children) == 0 {
				continue
			}
		} else if c.text == "" {
			continue
		}
		nonEmpty = append(nonEmpty, c)
	}
	if el.Role == roleSide {
		nonEmpty = cleanSideSeparators(nonEmpty)
	}
	el.Children = nonEmpty
}

// applyWidthAwareEllipsis places ellipsis on the lowest-priority surviving row while keeping
// that row's logical column width strictly <= effWidth (when effWidth > 0), truncating
// strictly on Unicode grapheme boundaries, and protecting high-priority bottom-row core
// segments (sandbox and speed numeric values).
func applyWidthAwareEllipsis(root *element, ellipsis string, effWidth int) {
	applyWidthAwareEllipsisTarget(root, nil, ellipsis, effWidth)
}

func applyWidthAwareEllipsisTarget(root *element, preferredRow *element, ellipsis string, effWidth int) {
	if root == nil {
		return
	}
	targetRow := selectEllipsisTargetRow(root, preferredRow)
	if targetRow == nil {
		return
	}
	ellW := layout.MeasureVisibleWidth(ellipsis)

	if rowHasBottomCore(targetRow) {
		applyEllipsisProtectingBottomCore(targetRow, ellipsis, ellW, effWidth)
		return
	}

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

		// Preceding segments already consume >= effWidth - ellW; drop the lowest-priority segment and retry.
		if !dropLowestPrioritySegmentInSubtree(targetRow, false) {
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

func applyEllipsisProtectingBottomCore(targetRow *element, ellipsis string, ellW, effWidth int) {
	for attempt := 0; attempt < 32; attempt++ {
		parent, childIdx, seg := findLowestNonCoreSegment(targetRow)
		if seg == nil {
			// Only protected bottom-core segments (sandbox/speed) remain; never damage them.
			return
		}
		leaf := findLastTextLeaf(seg)
		if leaf == nil {
			return
		}
		if strings.HasSuffix(*leaf, ellipsis) {
			if effWidth <= 0 || logicalElemWidth(targetRow) <= effWidth {
				return
			}
		}

		curRowW := logicalElemWidth(targetRow)
		if effWidth <= 0 || curRowW+ellW <= effWidth {
			*leaf = *leaf + ellipsis
			return
		}

		leafW := layout.MeasureVisibleWidth(*leaf)
		otherW := curRowW - leafW
		availForLeaf := effWidth - otherW
		if availForLeaf >= ellW {
			prefixBudget := availForLeaf - ellW
			prefix := truncateGraphemesByWidth(*leaf, prefixBudget)
			*leaf = prefix + ellipsis
			return
		}

		// Non-core segment cannot even hold ellipsis within effWidth; drop it and try next non-core segment.
		parent.Children = append(parent.Children[:childIdx], parent.Children[childIdx+1:]...)
		stripOrphanSeparators(targetRow)
	}
}

func containsElement(root, target *element) bool {
	if root == nil || target == nil {
		return false
	}
	if root == target {
		return true
	}
	for _, c := range root.Children {
		if c.elem != nil && containsElement(c.elem, target) {
			return true
		}
	}
	return false
}

func selectEllipsisTargetRow(root, preferredRow *element) *element {
	if root == nil {
		return nil
	}
	if preferredRow != nil && len(preferredRow.Children) > 0 && containsElement(root, preferredRow) {
		return preferredRow
	}
	if root.Role == roleRoot || root.Type == "col" {
		// Pick surviving row with lowest PrunePriority (tie-break: last/bottom-most row).
		var best *element
		for i := len(root.Children) - 1; i >= 0; i-- {
			sub := root.Children[i].elem
			if sub == nil || len(sub.Children) == 0 {
				continue
			}
			if best == nil || sub.PrunePriority < best.PrunePriority {
				best = sub
			}
		}
		return best
	}
	return root
}

func rowHasBottomCore(el *element) bool {
	if el == nil {
		return false
	}
	if el.Role == roleSegment && el.PrunePriority == prioBottomCore {
		return true
	}
	for _, c := range el.Children {
		if c.elem != nil && rowHasBottomCore(c.elem) {
			return true
		}
	}
	return false
}

func findLowestNonCoreSegment(root *element) (bestParent *element, bestIdx int, bestSeg *element) {
	bestIdx = -1
	order := 0
	bestOrder := -1
	var walk func(el *element)
	walk = func(el *element) {
		if el == nil {
			return
		}
		for i, c := range el.Children {
			sub := c.elem
			if sub == nil || sub.Role == roleSeparator {
				continue
			}
			if sub.Role == roleSegment || sub.Role == roleBar || sub.Role == roleNotice {
				order++
				if sub.PrunePriority < prioBottomCore {
					if bestSeg == nil || sub.PrunePriority < bestSeg.PrunePriority ||
						(sub.PrunePriority == bestSeg.PrunePriority && order > bestOrder) {
						bestParent = el
						bestIdx = i
						bestSeg = sub
						bestOrder = order
					}
				}
				continue
			}
			if sub.Type == "row" || sub.Type == "col" {
				walk(sub)
			}
		}
	}
	walk(root)
	return bestParent, bestIdx, bestSeg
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

// capLeafBytes trims leaf UTF-8 bytes down to budget by reserving budget for higher-priority
// elements (identity and bottom rows) first and shrinking/dropping lowest-priority activity
// leaves first on Unicode grapheme boundaries.
func capLeafBytes(root *element, budget int, ellipsis string) {
	if root == nil || budget < 0 {
		return
	}
	type leafRef struct {
		textPtr *string
		prio    int
		order   int
	}
	var leaves []leafRef
	totalBytes := 0
	order := 0

	var collect func(el *element, inheritedPrio int)
	collect = func(el *element, inheritedPrio int) {
		if el == nil || el.Role == roleSeparator {
			return
		}
		prio := inheritedPrio
		if el.PrunePriority > 0 {
			prio = el.PrunePriority
		}
		for i := range el.Children {
			if el.Children[i].elem != nil {
				collect(el.Children[i].elem, prio)
			} else {
				order++
				totalBytes += len(el.Children[i].text)
				leaves = append(leaves, leafRef{
					textPtr: &el.Children[i].text,
					prio:    prio,
					order:   order,
				})
			}
		}
	}
	collect(root, prioActivity)

	if totalBytes <= budget {
		return
	}
	excess := totalBytes - budget

	// Sort lowest priority first; within equal priority, trim latest/rightmost leaves first.
	slices.SortFunc(leaves, func(a, b leafRef) int {
		if a.prio != b.prio {
			return a.prio - b.prio
		}
		return b.order - a.order
	})

	for _, lf := range leaves {
		if excess <= 0 {
			break
		}
		curLen := len(*lf.textPtr)
		if curLen == 0 {
			continue
		}
		if curLen <= excess {
			*lf.textPtr = ""
			excess -= curLen
		} else {
			targetBytes := curLen - excess
			*lf.textPtr = truncateUTF8Bytes(*lf.textPtr, targetBytes, ellipsis)
			excess = 0
		}
	}
	stripOrphanSeparators(root)
}

func dropLastLeafOrRow(el *element) bool {
	ok, _ := dropLowestPriorityUnit(el)
	return ok
}

func dropLowestPriorityUnit(el *element) (bool, *element) {
	if el == nil || len(el.Children) == 0 {
		return false, nil
	}
	// Multi-row root container: target the lowest-priority row (tie-break: bottom-most/highest index).
	if el.Role == roleRoot || el.Type == "col" {
		victimIdx := -1
		for i := len(el.Children) - 1; i >= 0; i-- {
			sub := el.Children[i].elem
			if sub == nil || len(sub.Children) == 0 {
				continue
			}
			if victimIdx < 0 || sub.PrunePriority < el.Children[victimIdx].elem.PrunePriority {
				victimIdx = i
			}
		}
		if victimIdx < 0 {
			return false, nil
		}
		victimRow := el.Children[victimIdx].elem
		allowEmpty := len(el.Children) > 1
		if dropLowestPrioritySegmentInSubtree(victimRow, allowEmpty) {
			stripOrphanSeparators(victimRow)
			if len(victimRow.Children) == 0 {
				el.Children = append(el.Children[:victimIdx], el.Children[victimIdx+1:]...)
				return true, nil
			}
			return true, victimRow
		}
		if allowEmpty {
			el.Children = append(el.Children[:victimIdx], el.Children[victimIdx+1:]...)
			return true, nil
		}
		return false, nil
	}

	// Single row or side container: drop its lowest-priority segment while keeping >= 1 surviving segment.
	if dropLowestPrioritySegmentInSubtree(el, false) {
		stripOrphanSeparators(el)
		return true, el
	}
	return false, nil
}

func dropLowestPrioritySegmentInSubtree(container *element, allowEmpty bool) bool {
	type segCandidate struct {
		parent   *element
		childIdx int
		prio     int
		order    int
	}
	var cands []segCandidate
	order := 0

	var collect func(el *element)
	collect = func(el *element) {
		if el == nil {
			return
		}
		for i, c := range el.Children {
			sub := c.elem
			if sub == nil {
				order++
				cands = append(cands, segCandidate{
					parent:   el,
					childIdx: i,
					prio:     el.PrunePriority,
					order:    order,
				})
				continue
			}
			if sub.Role == roleSeparator {
				continue
			}
			if sub.Role == roleSegment || sub.Role == roleBar || sub.Role == roleNotice ||
				(sub.Type != "row" && sub.Type != "col") {
				order++
				cands = append(cands, segCandidate{
					parent:   el,
					childIdx: i,
					prio:     sub.PrunePriority,
					order:    order,
				})
				continue
			}
			collect(sub)
		}
	}
	collect(container)

	if len(cands) == 0 {
		return false
	}
	if !allowEmpty && len(cands) <= 1 {
		return false
	}

	// Pick lowest PrunePriority; tie-break by rightmost/latest order.
	best := cands[len(cands)-1]
	for i := len(cands) - 2; i >= 0; i-- {
		if cands[i].prio < best.prio {
			best = cands[i]
		}
	}
	best.parent.Children = append(best.parent.Children[:best.childIdx], best.parent.Children[best.childIdx+1:]...)
	if best.parent.Role == roleSide {
		best.parent.Children = cleanSideSeparators(best.parent.Children)
	}
	return true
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
