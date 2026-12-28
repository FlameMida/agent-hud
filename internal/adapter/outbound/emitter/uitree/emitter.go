package uitree

import (
	"net/url"
	"strings"
	"unicode"

	"github.com/FlameMida/agent-hud/internal/domain/config"
	"github.com/FlameMida/agent-hud/internal/domain/layout"
)

type elemRole uint8

const (
	roleGeneric elemRole = iota
	roleRoot
	roleRow
	roleSide
	roleSegment
	roleSeparator
	roleBar
	roleNotice
)

const (
	prioSeparator      = 0
	prioActivity       = 10
	prioSecondaryQuota = 20
	prioEnvironment    = 25
	prioPrimaryQuota   = 30
	prioSupporting     = 35
	prioMetrics        = 40
	prioNotice         = 45
	prioBottom         = 50
	prioBottomCore     = 55
	prioIdentity       = 60
)

type uiChild struct {
	text string
	elem *element
}

type element struct {
	Type          string
	Role          elemRole
	PrunePriority int // internal non-serialized priority for limit enforcement
	RowProps      *rowProps
	ColProps      *colProps
	TextProps     *textProps
	LinkProps     *linkProps
	Children      []uiChild
}

type rowProps struct {
	Gap     int
	Wrap    string
	Justify string
}

type colProps struct {
	Gap int
}

type textProps struct {
	Color  string
	Weight string
}

type linkProps struct {
	Href string
}

// Emitter serializes LayoutIR into Codex CLI UiTree JSON.
type Emitter struct{}

// NewEmitter creates a Codex UiTree target emitter.
func NewEmitter() *Emitter {
	return &Emitter{}
}

type sepClass struct {
	gap     int
	sepText string // "" omits separator element node
}

// classifySeparator maps a sanitized separator string into 4 exact classes guaranteeing
// zero logical column width drift against ansi.Emitter:
//  1. Zero-width ("" or MeasureVisibleWidth == 0, e.g., sanitized "\t"): gap=0, omit separator node
//  2. Pure ASCII spaces ' ' (e.g., "  "): gap=len(sep), omit separator node
//  3. Exactly 1 leading & 1 trailing ASCII space around non-empty core (e.g., " │ "): gap=1, core
//  4. All other non-empty separators ("|", " |", "| ", "  |  ", "\u3000|\u3000"): gap=0, verbatim sep
func classifySeparator(sep string) sepClass {
	if sep == "" || layout.MeasureVisibleWidth(sep) == 0 {
		return sepClass{gap: 0, sepText: ""}
	}
	if strings.Trim(sep, " ") == "" {
		return sepClass{gap: len(sep), sepText: ""}
	}
	if len(sep) >= 3 && sep[0] == ' ' && sep[len(sep)-1] == ' ' {
		core := sep[1 : len(sep)-1]
		if core != "" && core[0] != ' ' && core[len(core)-1] != ' ' && layout.MeasureVisibleWidth(core) > 0 {
			return sepClass{gap: 1, sepText: core}
		}
	}
	return sepClass{gap: 0, sepText: sep}
}

// Emit serializes LayoutIR into Codex UiTree JSON constrained by Codex version gates,
// 4-class zero-drift separators, explicit theme overrides, and width-aware hard limits.
func (e *Emitter) Emit(ir layout.LayoutIR, theme config.ThemeSpec, widthBudget int) ([]byte, error) {
	if ir.HostWidth < 0 || widthBudget < 0 {
		return []byte("null"), nil
	}
	if theme.Colors == (config.ColorPalette{}) {
		theme.Colors = config.DefaultTheme().Colors
	}
	ascii := strings.EqualFold(theme.Icons, "ascii")

	var sep string
	if ir.Separator != "" {
		sep = layout.SanitizeSeparator(ir.Separator)
	} else if theme.Separator != "" {
		sep = layout.SanitizeSeparator(theme.Separator)
	} else if ascii {
		sep = " | "
	} else {
		sep = "  "
	}
	sc := classifySeparator(sep)

	ellipsis := "…"
	if ascii {
		ellipsis = "."
	}

	effWidth := ir.ContentWidth
	if effWidth == 0 && widthBudget > 0 {
		effWidth = widthBudget
	}

	alignMode := ir.AlignMode
	if alignMode != "flow" {
		alignMode = "between"
	}

	var rows []*element
	for _, r := range ir.Rows {
		leftSide, hasLeft := buildSideElement(r.Left, sep, sc, ascii, theme)
		rightSide, hasRight := buildSideElement(r.Right, sep, sc, ascii, theme)
		if !hasLeft && !hasRight {
			continue
		}

		rowMinGap := r.MinGap
		if rowMinGap <= 0 {
			rowMinGap = ir.MinGap
		}
		if rowMinGap <= 0 {
			rowMinGap = config.DefaultMinGap
		}
		rPrio := rowPrunePriority(r)

		switch {
		case hasLeft && hasRight:
			if alignMode == "flow" {
				combined := make([]uiChild, 0, len(leftSide.Children)+1+len(rightSide.Children))
				if leftSide.RowProps.Gap == sc.gap {
					combined = append(combined, leftSide.Children...)
				} else {
					combined = append(combined, uiChild{elem: leftSide})
				}
				if sc.sepText != "" {
					combined = append(combined, makeSeparatorChild(sc.sepText, theme))
				}
				if rightSide.RowProps.Gap == sc.gap {
					combined = append(combined, rightSide.Children...)
				} else {
					combined = append(combined, uiChild{elem: rightSide})
				}
				rows = append(rows, &element{
					Type:          "row",
					Role:          roleSide,
					PrunePriority: rPrio,
					RowProps:      &rowProps{Gap: sc.gap, Wrap: "wrap"},
					Children:      combined,
				})
			} else {
				rows = append(rows, &element{
					Type:          "row",
					Role:          roleRow,
					PrunePriority: rPrio,
					RowProps:      &rowProps{Gap: rowMinGap, Justify: "between", Wrap: "wrap"},
					Children:      []uiChild{{elem: leftSide}, {elem: rightSide}},
				})
			}
		case hasRight:
			if alignMode != "flow" {
				rightSide.RowProps.Justify = "end"
			}
			rightSide.PrunePriority = rPrio
			rows = append(rows, rightSide)
		default:
			leftSide.PrunePriority = rPrio
			rows = append(rows, leftSide)
		}
	}

	if noticeLine := layout.FormatNoticeLine(ir.Notice, ascii, effWidth); noticeLine != "" {
		noticeColor := resolveColor(layout.RoleWarn, theme)
		var tp *textProps
		if noticeColor != "" {
			tp = &textProps{Color: noticeColor}
		}
		noticeElem := &element{
			Type:          "text",
			Role:          roleNotice,
			PrunePriority: prioNotice,
			TextProps:     tp,
			Children:      []uiChild{{text: noticeLine}},
		}
		rows = append(rows, &element{
			Type:          "row",
			Role:          roleRow,
			PrunePriority: prioNotice,
			RowProps:      &rowProps{Gap: 0, Wrap: "wrap"},
			Children:      []uiChild{{elem: noticeElem}},
		})
	}

	if len(rows) == 0 {
		return []byte("null"), nil
	}

	var root *element
	if len(rows) == 1 {
		root = rows[0]
	} else {
		rowKids := make([]uiChild, len(rows))
		for i, r := range rows {
			rowKids[i] = uiChild{elem: r}
		}
		if SupportsCol(ir.HostVersion) {
			colGap := ir.RowGap
			if colGap < 0 {
				colGap = 0
			}
			root = &element{
				Type:     "col",
				Role:     roleRoot,
				ColProps: &colProps{Gap: colGap},
				Children: rowKids,
			}
		} else {
			root = &element{
				Type:     "row",
				Role:     roleRoot,
				RowProps: &rowProps{Gap: 3, Wrap: "wrap"},
				Children: rowKids,
			}
		}
	}

	return enforceLimits(root, ellipsis, effWidth)
}

func segmentPrunePriority(id string) int {
	switch id {
	case "status", "model":
		return prioIdentity
	case "sandbox", "speed":
		return prioBottomCore
	case "mcp":
		return prioBottom
	case "context":
		return prioMetrics
	case "project", "git", "duration", "cost", "cache", "tokens":
		return prioSupporting
	case "quota", "quota:primary":
		return prioPrimaryQuota
	case "environment":
		return prioEnvironment
	case "quota:secondary":
		return prioSecondaryQuota
	default:
		return prioActivity
	}
}

func rowPrunePriority(r layout.RowNode) int {
	switch r.Role {
	case layout.RowRoleIdentity:
		return prioIdentity
	case layout.RowRoleBottom:
		return prioBottomCore
	case layout.RowRoleMetrics:
		return prioMetrics
	case layout.RowRolePrimaryQuota:
		return prioPrimaryQuota
	case layout.RowRoleSecondaryQuota:
		return prioSecondaryQuota
	case layout.RowRoleActivity:
		return prioActivity
	}
	best := prioActivity
	for _, s := range r.Left {
		if p := segmentPrunePriority(s.ID); p > best {
			best = p
		}
	}
	for _, s := range r.Right {
		if p := segmentPrunePriority(s.ID); p > best {
			best = p
		}
	}
	return best
}

func propagatePriority(el *element, prio int) {
	if el == nil {
		return
	}
	el.PrunePriority = prio
	for _, c := range el.Children {
		if c.elem != nil {
			propagatePriority(c.elem, prio)
		}
	}
}

func makeSeparatorChild(sepText string, theme config.ThemeSpec) uiChild {
	sepColor := resolveColor(layout.RoleSeparator, theme)
	var tp *textProps
	if sepColor != "" {
		tp = &textProps{Color: sepColor}
	}
	// Always emit an explicit element node (never bare string) so row(gap > 0) never merges children.
	return uiChild{
		elem: &element{
			Type:          "text",
			Role:          roleSeparator,
			PrunePriority: prioSeparator,
			TextProps:     tp,
			Children:      []uiChild{{text: sepText}},
		},
	}
}

type builtSegItem struct {
	seg layout.SegmentNode
	el  *element
}

func buildSideElement(segs []layout.SegmentNode, mainSep string, mainSC sepClass, ascii bool, theme config.ThemeSpec) (*element, bool) {
	items := make([]builtSegItem, 0, len(segs))
	maxPrio := prioActivity
	for _, seg := range segs {
		el, ok := segmentToElement(seg, theme)
		if !ok {
			continue
		}
		if el.PrunePriority > maxPrio {
			maxPrio = el.PrunePriority
		}
		items = append(items, builtSegItem{seg: seg, el: el})
	}
	if len(items) == 0 {
		return nil, false
	}

	// Fast path: when all non-empty items on this side belong to a single compact group (>= 2 items),
	// emit the compact group separator directly on the side row (zero extra wrapper depth).
	if len(items) >= 2 && items[0].seg.CompactGroup != "" {
		allSameGroup := true
		for i := 1; i < len(items); i++ {
			if items[i].seg.CompactGroup != items[0].seg.CompactGroup {
				allSameGroup = false
				break
			}
		}
		if allSameGroup {
			groupSep := layout.InterSegmentSeparator(items[0].seg, items[1].seg, mainSep, ascii)
			groupSC := classifySeparator(groupSep)
			kids := joinBuiltItems(items, groupSC, theme)
			return &element{
				Type:          "row",
				Role:          roleSide,
				PrunePriority: maxPrio,
				RowProps:      &rowProps{Gap: groupSC.gap, Wrap: "wrap"},
				Children:      kids,
			}, true
		}
	}

	// General path: partition contiguous runs of identical non-empty CompactGroup (len >= 2)
	// into inner gap=1 dot-separated side rows while keeping main segments on the outer gap=mainSC.gap row.
	var outerKids []uiChild
	for i := 0; i < len(items); {
		var childElem *element
		grp := items[i].seg.CompactGroup
		j := i + 1
		if grp != "" {
			for j < len(items) && items[j].seg.CompactGroup == grp {
				j++
			}
		}
		if j-i >= 2 {
			run := items[i:j]
			groupSep := layout.InterSegmentSeparator(run[0].seg, run[1].seg, mainSep, ascii)
			groupSC := classifySeparator(groupSep)
			if groupSC == mainSC {
				for _, it := range run {
					if len(outerKids) > 0 && mainSC.sepText != "" {
						outerKids = append(outerKids, makeSeparatorChild(mainSC.sepText, theme))
					}
					outerKids = append(outerKids, uiChild{elem: it.el})
				}
				i = j
				continue
			}
			runMaxPrio := prioActivity
			for _, it := range run {
				if it.el.PrunePriority > runMaxPrio {
					runMaxPrio = it.el.PrunePriority
				}
			}
			childElem = &element{
				Type:          "row",
				Role:          roleSide,
				PrunePriority: runMaxPrio,
				RowProps:      &rowProps{Gap: groupSC.gap, Wrap: "wrap"},
				Children:      joinBuiltItems(run, groupSC, theme),
			}
		} else {
			childElem = items[i].el
		}

		if len(outerKids) > 0 && mainSC.sepText != "" {
			outerKids = append(outerKids, makeSeparatorChild(mainSC.sepText, theme))
		}
		outerKids = append(outerKids, uiChild{elem: childElem})
		i = j
	}

	return &element{
		Type:          "row",
		Role:          roleSide,
		PrunePriority: maxPrio,
		RowProps:      &rowProps{Gap: mainSC.gap, Wrap: "wrap"},
		Children:      outerKids,
	}, true
}

func joinBuiltItems(items []builtSegItem, sc sepClass, theme config.ThemeSpec) []uiChild {
	out := make([]uiChild, 0, len(items)*2)
	for i, it := range items {
		if i > 0 && sc.sepText != "" {
			out = append(out, makeSeparatorChild(sc.sepText, theme))
		}
		out = append(out, uiChild{elem: it.el})
	}
	return out
}

type styledRun struct {
	text  string
	color string
	bold  bool
	href  string
	isBar bool
}

// segmentToElement converts a single SegmentNode into an explicit UiTree element
// (text, link, or gap=0 row preserving exact intra-segment spaces without TrimSpace).
// Always returns a non-nil *element (never a bare string) so parent row(gap > 0) containers
// never allow Codex to merge adjacent bare string children.
func segmentToElement(seg layout.SegmentNode, theme config.ThemeSpec) (*element, bool) {
	var runs []styledRun
	for _, sp := range seg.Spans {
		txt := layout.SanitizeText(sp.Text)
		if txt == "" {
			continue
		}
		bold := sp.Bold
		if sp.Capsule {
			txt = "[" + txt + "]"
			bold = true
		}
		col := resolveColor(sp.Role, theme)
		href := ""
		if sp.Kind == layout.SpanLink && sp.URL != "" {
			href = sanitizeCodexLinkHref(sp.URL)
		}
		isBar := sp.Kind == layout.SpanBar

		if len(runs) > 0 {
			last := &runs[len(runs)-1]
			if last.color == col && last.bold == bold && last.href == href && last.isBar == isBar {
				last.text += txt
				continue
			}
		}
		runs = append(runs, styledRun{
			text:  txt,
			color: col,
			bold:  bold,
			href:  href,
			isBar: isBar,
		})
	}

	if len(runs) == 0 {
		return nil, false
	}
	prio := segmentPrunePriority(seg.ID)
	if len(runs) == 1 {
		el := runToExplicitElement(runs[0], roleSegment)
		propagatePriority(el, prio)
		return el, true
	}

	kids := make([]uiChild, 0, len(runs))
	for i := 0; i < len(runs); {
		if runs[i].isBar {
			j := i + 1
			for j < len(runs) && runs[j].isBar {
				j++
			}
			if j-i > 1 {
				barKids := make([]uiChild, 0, j-i)
				for k := i; k < j; k++ {
					barKids = append(barKids, uiChild{elem: runToExplicitElement(runs[k], roleBar)})
				}
				kids = append(kids, uiChild{
					elem: &element{
						Type:     "row",
						Role:     roleBar,
						RowProps: &rowProps{Gap: 0},
						Children: barKids,
					},
				})
				i = j
				continue
			}
		}
		kids = append(kids, uiChild{elem: runToExplicitElement(runs[i], roleGeneric)})
		i++
	}

	if len(kids) == 1 && kids[0].elem != nil {
		kids[0].elem.Role = roleSegment
		propagatePriority(kids[0].elem, prio)
		return kids[0].elem, true
	}
	segEl := &element{
		Type:     "row",
		Role:     roleSegment,
		RowProps: &rowProps{Gap: 0},
		Children: kids,
	}
	propagatePriority(segEl, prio)
	return segEl, true
}

func runToExplicitElement(r styledRun, role elemRole) *element {
	var tp *textProps
	if r.color != "" || r.bold {
		tp = &textProps{Color: r.color}
		if r.bold {
			tp.Weight = "bold"
		}
	}
	textEl := &element{
		Type:      "text",
		Role:      role,
		TextProps: tp,
		Children:  []uiChild{{text: r.text}},
	}
	if r.href != "" {
		return &element{
			Type:      "link",
			Role:      role,
			LinkProps: &linkProps{Href: r.href},
			Children:  []uiChild{{elem: textEl}},
		}
	}
	return textEl
}

// sanitizeCodexLinkHref enforces Codex LinkHref rules:
// absolute HTTP(S) URL with non-empty hostname, no userinfo, no control/whitespace characters, at most 8 KiB UTF-8.
func sanitizeCodexLinkHref(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || len(trimmed) > MaxLinkHrefBytes {
		return ""
	}
	for _, r := range trimmed {
		if unicode.IsSpace(r) {
			return ""
		}
	}
	cleaned := layout.SanitizeText(trimmed)
	if cleaned != trimmed || len(cleaned) > MaxLinkHrefBytes {
		return ""
	}
	parsed, err := url.Parse(cleaned)
	if err != nil || parsed.Hostname() == "" || parsed.User != nil {
		return ""
	}
	scheme := strings.ToLower(parsed.Scheme)
	if scheme != "http" && scheme != "https" {
		return ""
	}
	return cleaned
}
