package uitree

import (
	"net/url"
	"strings"
	"unicode"

	"github.com/maverick/agent-hud/internal/domain/config"
	"github.com/maverick/agent-hud/internal/domain/layout"
)

type uiChild struct {
	text string
	elem *element
}

type element struct {
	Type      string
	RowProps  *rowProps
	ColProps  *colProps
	TextProps *textProps
	LinkProps *linkProps
	Children  []uiChild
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

// Emit serializes LayoutIR into Codex UiTree JSON constrained by Codex version gates and hard limits.
func (e *Emitter) Emit(ir layout.LayoutIR, theme config.ThemeSpec, _ int) ([]byte, error) {
	if theme.Colors == (config.ColorPalette{}) {
		theme.Colors = config.DefaultTheme().Colors
	}
	ascii := strings.EqualFold(theme.Icons, "ascii")
	sep := ir.Separator
	if sep == "" {
		sep = theme.Separator
	}
	if sep == "" {
		if ascii {
			sep = " | "
		} else {
			sep = " │ "
		}
	}
	sep = layout.SanitizeText(sep)

	ellipsis := "…"
	if ascii {
		ellipsis = "."
	}

	var rows []*element
	for _, r := range ir.Rows {
		leftSpans := joinCleanedSegments(r.Left, sep)
		rightSpans := joinCleanedSegments(r.Right, sep)
		if len(leftSpans) == 0 && len(rightSpans) == 0 {
			continue
		}

		leftKids := spansToChildren(leftSpans, theme)
		rightKids := spansToChildren(rightSpans, theme)
		if len(leftKids) == 0 && len(rightKids) == 0 {
			continue
		}

		switch {
		case len(leftKids) > 0 && len(rightKids) > 0:
			leftRow := &element{
				Type:     "row",
				RowProps: &rowProps{Gap: 1, Wrap: "wrap"},
				Children: leftKids,
			}
			rightRow := &element{
				Type:     "row",
				RowProps: &rowProps{Gap: 1, Wrap: "wrap"},
				Children: rightKids,
			}
			rows = append(rows, &element{
				Type:     "row",
				RowProps: &rowProps{Gap: 1, Justify: "between", Wrap: "wrap"},
				Children: []uiChild{{elem: leftRow}, {elem: rightRow}},
			})
		case len(rightKids) > 0:
			rows = append(rows, &element{
				Type:     "row",
				RowProps: &rowProps{Gap: 1, Justify: "end", Wrap: "wrap"},
				Children: rightKids,
			})
		default:
			rows = append(rows, &element{
				Type:     "row",
				RowProps: &rowProps{Gap: 1, Wrap: "wrap"},
				Children: leftKids,
			})
		}
	}

	if notice := layout.SanitizeText(strings.TrimSpace(ir.Notice)); notice != "" {
		prefix := "⚠ "
		if ascii {
			prefix = "! "
		}
		noticeColor := resolveColor(layout.RoleWarn, theme)
		noticeChild := uiChild{text: prefix + notice}
		if noticeColor != "" {
			noticeChild = uiChild{
				elem: &element{
					Type:      "text",
					TextProps: &textProps{Color: noticeColor},
					Children:  []uiChild{{text: prefix + notice}},
				},
			}
		}
		rows = append(rows, &element{
			Type:     "row",
			RowProps: &rowProps{Gap: 0, Wrap: "wrap"},
			Children: []uiChild{noticeChild},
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
			root = &element{
				Type:     "col",
				ColProps: &colProps{Gap: 0},
				Children: rowKids,
			}
		} else {
			root = &element{
				Type:     "row",
				RowProps: &rowProps{Gap: 3, Wrap: "wrap"},
				Children: rowKids,
			}
		}
	}

	return enforceLimits(root, ellipsis)
}

func joinCleanedSegments(segs []layout.SegmentNode, sep string) []layout.Span {
	var out []layout.Span
	first := true
	for _, seg := range segs {
		var cleaned []layout.Span
		for _, sp := range seg.Spans {
			txt := layout.SanitizeText(sp.Text)
			if txt == "" {
				continue
			}
			cp := sp
			cp.Text = txt
			cleaned = append(cleaned, cp)
		}
		if len(cleaned) == 0 {
			continue
		}
		if !first && sep != "" {
			out = append(out, layout.Span{
				Kind: layout.SpanText,
				Text: sep,
				Role: layout.RoleSeparator,
			})
		}
		out = append(out, cleaned...)
		first = false
	}
	return out
}

type styledRun struct {
	text  string
	color string
	bold  bool
	href  string
}

func spansToChildren(spans []layout.Span, theme config.ThemeSpec) []uiChild {
	var runs []styledRun
	for _, sp := range spans {
		if sp.Text == "" {
			continue
		}
		col := resolveColor(sp.Role, theme)
		href := ""
		if sp.Kind == layout.SpanLink && sp.URL != "" {
			href = sanitizeCodexLinkHref(sp.URL)
		}

		if len(runs) > 0 {
			last := &runs[len(runs)-1]
			if last.color == col && last.bold == sp.Bold && last.href == href {
				last.text += sp.Text
				continue
			}
		}
		runs = append(runs, styledRun{
			text:  sp.Text,
			color: col,
			bold:  sp.Bold,
			href:  href,
		})
	}

	out := make([]uiChild, 0, len(runs))
	for _, r := range runs {
		txt := strings.TrimSpace(r.text)
		if txt == "" {
			continue
		}
		inner := uiChild{text: txt}
		if r.color != "" || r.bold {
			tp := &textProps{Color: r.color}
			if r.bold {
				tp.Weight = "bold"
			}
			inner = uiChild{
				elem: &element{
					Type:      "text",
					TextProps: tp,
					Children:  []uiChild{{text: txt}},
				},
			}
		}
		if r.href != "" {
			out = append(out, uiChild{
				elem: &element{
					Type:      "link",
					LinkProps: &linkProps{Href: r.href},
					Children:  []uiChild{inner},
				},
			})
		} else {
			out = append(out, inner)
		}
	}
	return out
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
