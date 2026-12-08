package ansi

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/rivo/uniseg"

	"github.com/FlameMida/agent-hud/internal/domain/config"
	"github.com/FlameMida/agent-hud/internal/domain/layout"
)

const sgrReset = "\x1b[0m"

// Emitter serializes LayoutIR into sanitized terminal ANSI sequences.
type Emitter struct{}

// NewEmitter creates an ANSI target emitter.
func NewEmitter() *Emitter {
	return &Emitter{}
}

// Emit renders LayoutIR into ANSI-colored terminal lines constrained by widthBudget.
func (e *Emitter) Emit(ir layout.LayoutIR, theme config.ThemeSpec, widthBudget int) ([]byte, error) {
	if theme.Colors == (config.ColorPalette{}) {
		theme.Colors = config.DefaultTheme().Colors
	}
	sep := ir.Separator
	if sep == "" {
		sep = theme.Separator
	}
	if sep == "" {
		if strings.EqualFold(theme.Icons, "ascii") {
			sep = " | "
		} else {
			sep = " │ "
		}
	}
	sep = SanitizeText(sep)

	var lines []string
	for _, row := range ir.Rows {
		leftSpans := joinSegments(row.Left, sep)
		rightSpans := joinSegments(row.Right, sep)
		if len(leftSpans) == 0 && len(rightSpans) == 0 {
			continue
		}

		leftW := measureSpans(leftSpans)
		rightW := measureSpans(rightSpans)

		if len(rightSpans) == 0 {
			lines = append(lines, renderSpansTruncated(leftSpans, theme, widthBudget))
			continue
		}
		if len(leftSpans) == 0 {
			if widthBudget > 0 && rightW < widthBudget {
				pad := strings.Repeat(" ", widthBudget-rightW)
				lines = append(lines, pad+renderSpansTruncated(rightSpans, theme, widthBudget))
			} else {
				lines = append(lines, renderSpansTruncated(rightSpans, theme, widthBudget))
			}
			continue
		}

		if widthBudget <= 0 {
			combined := make([]layout.Span, 0, len(leftSpans)+1+len(rightSpans))
			combined = append(combined, leftSpans...)
			combined = append(combined, layout.Span{Kind: layout.SpanText, Text: "  "})
			combined = append(combined, rightSpans...)
			lines = append(lines, renderSpansTruncated(combined, theme, 0))
			continue
		}

		if leftW+1+rightW <= widthBudget {
			gap := widthBudget - leftW - rightW
			leftStr := renderSpans(leftSpans, theme)
			rightStr := renderSpans(rightSpans, theme)
			lines = append(lines, leftStr+strings.Repeat(" ", gap)+rightStr)
		} else {
			// Split into stacked lines when left + right exceed available width budget.
			lines = append(lines, renderSpansTruncated(leftSpans, theme, widthBudget))
			lines = append(lines, renderSpansTruncated(rightSpans, theme, widthBudget))
		}
	}

	if notice := SanitizeText(strings.TrimSpace(ir.Notice)); notice != "" {
		prefix := "⚠ "
		if strings.EqualFold(theme.Icons, "ascii") {
			prefix = "! "
		}
		noticeSpans := []layout.Span{{
			Kind: layout.SpanText,
			Text: prefix + notice,
			Role: layout.RoleWarn,
		}}
		lines = append(lines, renderSpansTruncated(noticeSpans, theme, widthBudget))
	}

	if len(lines) == 0 {
		return nil, nil
	}
	return []byte(strings.Join(lines, "\n") + "\n"), nil
}

func joinSegments(segs []layout.SegmentNode, sep string) []layout.Span {
	var out []layout.Span
	first := true
	for _, seg := range segs {
		var cleaned []layout.Span
		for _, sp := range seg.Spans {
			txt := SanitizeText(sp.Text)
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

func measureSpans(spans []layout.Span) int {
	total := 0
	for _, sp := range spans {
		total += uniseg.StringWidth(sp.Text)
	}
	return total
}

func renderSpansTruncated(spans []layout.Span, theme config.ThemeSpec, maxWidth int) string {
	if maxWidth <= 0 {
		return renderSpans(spans, theme)
	}
	if measureSpans(spans) <= maxWidth {
		return renderSpans(spans, theme)
	}

	ellipsis := "…"
	ellipsisW := 1
	if strings.EqualFold(theme.Icons, "ascii") {
		ellipsis = "."
		ellipsisW = 1
	}
	budget := maxWidth - ellipsisW
	if budget < 0 {
		budget = 0
	}

	var truncated []layout.Span
	used := 0
	for _, sp := range spans {
		if used >= budget {
			break
		}
		w := uniseg.StringWidth(sp.Text)
		if used+w <= budget {
			truncated = append(truncated, sp)
			used += w
			continue
		}
		rem := budget - used
		part := truncateGraphemes(sp.Text, rem)
		if part != "" {
			cp := sp
			cp.Text = part
			truncated = append(truncated, cp)
			used += uniseg.StringWidth(part)
		}
		break
	}
	if maxWidth >= ellipsisW {
		truncated = append(truncated, layout.Span{
			Kind: layout.SpanText,
			Text: ellipsis,
			Role: layout.RoleMuted,
		})
	}
	return renderSpans(truncated, theme)
}

func truncateGraphemes(s string, maxCols int) string {
	if maxCols <= 0 {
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

func renderSpans(spans []layout.Span, theme config.ThemeSpec) string {
	var b strings.Builder
	styled := false
	for _, sp := range spans {
		if sp.Text == "" {
			continue
		}
		code := sgrForSpan(sp, theme)
		url := ""
		if sp.Kind == layout.SpanLink && sp.URL != "" {
			url = SanitizeURL(sp.URL)
		}

		if url != "" {
			b.WriteString("\x1b]8;;")
			b.WriteString(url)
			b.WriteString("\x07")
		}
		if code != "" {
			b.WriteString(code)
			styled = true
		}
		b.WriteString(sp.Text)
		if code != "" {
			b.WriteString(sgrReset)
		}
		if url != "" {
			b.WriteString("\x1b]8;;\x07")
		}
	}
	if styled && !strings.HasSuffix(b.String(), sgrReset) {
		b.WriteString(sgrReset)
	}
	return b.String()
}

func sgrForSpan(sp layout.Span, theme config.ThemeSpec) string {
	colorSpec := colorForRole(sp.Role, theme.Colors)
	fg := parseColorSGR(colorSpec)
	if fg == "" && !sp.Bold {
		return ""
	}
	if fg != "" && sp.Bold {
		return "\x1b[1;" + fg + "m"
	}
	if fg != "" {
		return "\x1b[" + fg + "m"
	}
	return "\x1b[1m"
}

func colorForRole(role layout.ColorRole, p config.ColorPalette) string {
	switch role {
	case layout.RoleOK:
		return p.OK
	case layout.RoleWarn:
		return p.Warn
	case layout.RoleCritical:
		return p.Critical
	case layout.RoleModel:
		return p.Model
	case layout.RoleProject:
		return p.Project
	case layout.RoleGit:
		return p.Git
	case layout.RoleMuted:
		return p.Muted
	case layout.RoleAccent:
		return p.Accent
	case layout.RoleSeparator:
		return p.Separator
	case layout.RoleNumber:
		return p.Number
	default:
		return ""
	}
}

func parseColorSGR(spec string) string {
	spec = strings.TrimSpace(strings.ToLower(spec))
	if spec == "" || spec == "default" {
		return ""
	}
	if strings.HasPrefix(spec, "#") && len(spec) == 7 {
		r, err1 := strconv.ParseUint(spec[1:3], 16, 8)
		g, err2 := strconv.ParseUint(spec[3:5], 16, 8)
		b, err3 := strconv.ParseUint(spec[5:7], 16, 8)
		if err1 == nil && err2 == nil && err3 == nil {
			return fmt.Sprintf("38;2;%d;%d;%d", r, g, b)
		}
		return ""
	}
	if n, err := strconv.Atoi(spec); err == nil && n >= 0 && n <= 255 {
		return fmt.Sprintf("38;5;%d", n)
	}
	switch spec {
	case "black":
		return "30"
	case "red":
		return "31"
	case "green":
		return "32"
	case "yellow":
		return "33"
	case "blue":
		return "34"
	case "magenta":
		return "35"
	case "cyan":
		return "36"
	case "white":
		return "37"
	case "bright_black", "gray", "grey":
		return "90"
	case "bright_red":
		return "91"
	case "bright_green":
		return "92"
	case "bright_yellow":
		return "93"
	case "bright_blue":
		return "94"
	case "bright_magenta":
		return "95"
	case "bright_cyan":
		return "96"
	case "bright_white":
		return "97"
	default:
		return ""
	}
}
