package layout

import (
	"strings"

	"github.com/rivo/uniseg"

	"github.com/FlameMida/agent-hud/internal/domain/config"
)

type pathKind uint8

const (
	pathRelative pathKind = iota
	pathPOSIX
	pathWinDrive
	pathUNC
	pathDriveRelative
)

type parsedPath struct {
	kind     pathKind
	anchor   string   // "/", "D:", "//server/share", or ""
	segments []string // path components below anchor, preserving interior/trailing spaces
}

// FormatSmartPath formats rawPath using cross-platform anchor detection, original-path
// non-root $HOME -> ~ substitution, full-path sensitivity detection/redaction, and
// 4-style progressive left-to-right-stop grapheme-safe compression.
// Pure domain logic with zero OS or net/url dependencies.
func FormatSmartPath(rawPath, homeDir string, spec config.PathSpec, maxCols int, ascii bool) (display string, sensitive bool) {
	if rawPath == "" {
		return "", false
	}

	// Step 1: Sanitize escape/control chars (preserving legal double & trailing spaces)
	// and parse path type + components on the ORIGINAL unredacted path.
	cleanRaw := SanitizeText(rawPath)
	if cleanRaw == "" {
		return "", false
	}
	p := parseCrossPlatformPath(cleanRaw)

	// Step 2: Match original non-root HomeDir of the exact same path type BEFORE redaction.
	anchor := p.anchor
	kind := p.kind
	segs := append([]string(nil), p.segments...)
	if homeDir != "" && (p.kind == pathPOSIX || p.kind == pathWinDrive || p.kind == pathUNC) {
		cleanHome := SanitizeText(homeDir)
		h := parseCrossPlatformPath(cleanHome)
		if h.kind == p.kind && len(h.segments) >= 1 && homeMatchesPath(p, h) {
			anchor = "~"
			segs = append([]string(nil), p.segments[len(h.segments):]...)
		}
	}

	// Step 3: Sensitivity detection covers the FULL original path rawPath.
	_, sensitive = RedactPathSensitive(rawPath)
	if sensitive {
		if len(segs) > 0 {
			redJoined, _ := RedactPathSensitive(strings.Join(segs, "/"))
			segs = splitNonEmptySlash(redJoined)
		}
		if anchor != "~" && anchor != "" && anchor != "/" {
			anchor, _ = RedactPathSensitive(anchor)
		}
	}

	// Step 4: Resolve style, depth, limit, and ellipsis.
	style := spec.Style
	if style == "" {
		style = config.DefaultPathStyle
	}
	depth := config.DefaultPathDepth
	if spec.Depth != nil && *spec.Depth > 0 {
		depth = *spec.Depth
	}
	limit := maxCols
	if limit <= 0 {
		if spec.MaxLength != nil && *spec.MaxLength > 0 {
			limit = *spec.MaxLength
		} else {
			limit = config.DefaultPathMaxLength
		}
	}
	ell := "…"
	if ascii {
		ell = "."
	}

	return compressPath(anchor, kind, segs, style, depth, limit, ell), sensitive
}

func parseCrossPlatformPath(raw string) parsedPath {
	// 1. UNC: \\host\share... or //host/share... (must not be ///...).
	if strings.HasPrefix(raw, `\\`) || (strings.HasPrefix(raw, "//") && !strings.HasPrefix(raw, "///")) {
		norm := strings.ReplaceAll(raw[2:], `\`, "/")
		parts := splitNonEmptySlash(norm)
		if len(parts) >= 2 {
			return parsedPath{
				kind:     pathUNC,
				anchor:   "//" + parts[0] + "/" + parts[1],
				segments: parts[2:],
			}
		}
	}

	// 2. Windows drive absolute: ^[A-Za-z]:[\\/]
	if len(raw) >= 3 && isASCIIAlpha(raw[0]) && raw[1] == ':' && (raw[2] == '\\' || raw[2] == '/') {
		norm := strings.ReplaceAll(raw[2:], `\`, "/")
		return parsedPath{
			kind:     pathWinDrive,
			anchor:   raw[:2],
			segments: splitNonEmptySlash(norm),
		}
	}

	// 3. Windows drive root without trailing slash ("D:") or drive-relative ("D:rel\repo").
	if len(raw) >= 2 && isASCIIAlpha(raw[0]) && raw[1] == ':' {
		if len(raw) == 2 {
			return parsedPath{
				kind:   pathWinDrive,
				anchor: raw[:2],
			}
		}
		norm := strings.ReplaceAll(raw[2:], `\`, "/")
		return parsedPath{
			kind:     pathDriveRelative,
			anchor:   raw[:2],
			segments: splitNonEmptySlash(norm),
		}
	}

	// 4. POSIX absolute: starts with "/" (preserves legal backslashes inside filenames).
	if strings.HasPrefix(raw, "/") {
		return parsedPath{
			kind:     pathPOSIX,
			anchor:   "/",
			segments: splitNonEmptySlash(raw),
		}
	}

	// 5. Relative path.
	return parsedPath{
		kind:     pathRelative,
		segments: splitNonEmptySlash(raw),
	}
}

func homeMatchesPath(p, h parsedPath) bool {
	if len(p.segments) < len(h.segments) {
		return false
	}
	switch p.kind {
	case pathPOSIX:
		for i := range h.segments {
			if p.segments[i] != h.segments[i] {
				return false
			}
		}
		return true
	case pathWinDrive, pathUNC:
		if !strings.EqualFold(p.anchor, h.anchor) {
			return false
		}
		for i := range h.segments {
			if !strings.EqualFold(p.segments[i], h.segments[i]) {
				return false
			}
		}
		return true
	default:
		return false
	}
}

func compressPath(anchor string, kind pathKind, segs []string, style string, depth, limit int, ell string) string {
	// Root-only path (e.g., "~", "/", "D:/", "//server/share").
	if len(segs) == 0 {
		root := joinPath(anchor, kind, nil)
		if MeasureVisibleWidth(root) <= limit {
			return root
		}
		return TruncateVisible(root, limit, ell)
	}

	leaf := segs[len(segs)-1]

	switch style {
	case "basename":
		if MeasureVisibleWidth(leaf) <= limit {
			return leaf
		}
		return TruncateVisible(leaf, limit, ell)

	case "tail":
		if len(segs) >= depth {
			tailSegs := append([]string(nil), segs[len(segs)-depth:]...)
			cand := strings.Join(tailSegs, "/")
			if MeasureVisibleWidth(cand) <= limit {
				return cand
			}
			// L1: left-to-right abbreviate intermediate segments of tailSegs.
			for i := 0; i < len(tailSegs)-1; i++ {
				tailSegs[i] = abbreviateSegment(tailSegs[i])
				cand = strings.Join(tailSegs, "/")
				if MeasureVisibleWidth(cand) <= limit {
					return cand
				}
			}
			// L3: …/<leaf>
			if len(tailSegs) >= 2 {
				l3 := ell + "/" + leaf
				if MeasureVisibleWidth(l3) <= limit {
					return l3
				}
			}
			// L4: leaf truncated
			return TruncateVisible(leaf, limit, ell)
		}
		// Fewer segments than depth: preserve anchor and follow L0 -> L1 -> L2 -> L3 -> L4.
		cur := append([]string(nil), segs...)
		cand := joinPath(anchor, kind, cur)
		if MeasureVisibleWidth(cand) <= limit {
			return cand
		}
		for i := 0; i < len(cur)-1; i++ {
			cur[i] = abbreviateSegment(cur[i])
			cand = joinPath(anchor, kind, cur)
			if MeasureVisibleWidth(cand) <= limit {
				return cand
			}
		}
		return compressFallbackL2L3L4(anchor, kind, segs, leaf, limit, ell)

	case "fish":
		fishSegs := make([]string, len(segs))
		for i := 0; i < len(segs)-1; i++ {
			fishSegs[i] = abbreviateSegment(segs[i])
		}
		fishSegs[len(segs)-1] = leaf
		cand := joinPath(anchor, kind, fishSegs)
		if MeasureVisibleWidth(cand) <= limit {
			return cand
		}
		return compressFallbackL2L3L4(anchor, kind, segs, leaf, limit, ell)

	default: // "full"
		// L0: full path.
		cand := joinPath(anchor, kind, segs)
		if MeasureVisibleWidth(cand) <= limit {
			return cand
		}
		// L1: abbreviate intermediate directories left-to-right, stopping at first <= limit.
		cur := append([]string(nil), segs...)
		for i := 0; i < len(cur)-1; i++ {
			cur[i] = abbreviateSegment(cur[i])
			cand = joinPath(anchor, kind, cur)
			if MeasureVisibleWidth(cand) <= limit {
				return cand
			}
		}
		return compressFallbackL2L3L4(anchor, kind, segs, leaf, limit, ell)
	}
}

func compressFallbackL2L3L4(anchor string, kind pathKind, segs []string, leaf string, limit int, ell string) string {
	// L2: <anchor>/…/<leaf>
	if anchor != "" && len(segs) >= 2 {
		l2 := joinAnchorEllipsisLeaf(anchor, kind, ell, leaf)
		if MeasureVisibleWidth(l2) <= limit {
			return l2
		}
	}
	// L3: …/<leaf>
	if len(segs) >= 2 || anchor != "" {
		l3 := ell + "/" + leaf
		if MeasureVisibleWidth(l3) <= limit {
			return l3
		}
	}
	// L4: <leaf> truncated at grapheme boundary.
	return TruncateVisible(leaf, limit, ell)
}

func joinPath(anchor string, kind pathKind, segs []string) string {
	switch {
	case anchor == "~":
		if len(segs) == 0 {
			return "~"
		}
		return "~/" + strings.Join(segs, "/")
	case anchor == "/":
		if len(segs) == 0 {
			return "/"
		}
		return "/" + strings.Join(segs, "/")
	case kind == pathWinDrive:
		if len(segs) == 0 {
			return anchor + "/"
		}
		return anchor + "/" + strings.Join(segs, "/")
	case kind == pathUNC:
		if len(segs) == 0 {
			return anchor
		}
		return anchor + "/" + strings.Join(segs, "/")
	case kind == pathDriveRelative:
		if len(segs) == 0 {
			return anchor
		}
		return anchor + strings.Join(segs, "/")
	default:
		return strings.Join(segs, "/")
	}
}

func joinAnchorEllipsisLeaf(anchor string, kind pathKind, ell, leaf string) string {
	switch {
	case anchor == "~":
		return "~/" + ell + "/" + leaf
	case anchor == "/":
		return "/" + ell + "/" + leaf
	case kind == pathWinDrive:
		return anchor + "/" + ell + "/" + leaf
	case kind == pathUNC:
		return anchor + "/" + ell + "/" + leaf
	case kind == pathDriveRelative:
		return anchor + ell + "/" + leaf
	default:
		return ell + "/" + leaf
	}
}

// abbreviateSegment returns the first grapheme cluster of seg (or "." + next grapheme cluster
// for hidden dot-directories like ".worktrees" -> ".w"), preserving redaction masks like "***".
func abbreviateSegment(seg string) string {
	if seg == "" || strings.Contains(seg, "***") {
		return seg
	}
	var abbr string
	if strings.HasPrefix(seg, ".") && len(seg) > 1 {
		g := uniseg.NewGraphemes(seg[1:])
		if g.Next() {
			abbr = "." + g.Str()
		} else {
			return seg
		}
	} else {
		g := uniseg.NewGraphemes(seg)
		if g.Next() {
			abbr = g.Str()
		} else {
			return seg
		}
	}
	if MeasureVisibleWidth(abbr) >= MeasureVisibleWidth(seg) {
		return seg
	}
	return abbr
}

func splitNonEmptySlash(s string) []string {
	raw := strings.Split(s, "/")
	var out []string
	for _, p := range raw {
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

func isASCIIAlpha(b byte) bool {
	return (b >= 'A' && b <= 'Z') || (b >= 'a' && b <= 'z')
}
