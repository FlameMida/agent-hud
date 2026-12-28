package ansi

import (
	"fmt"
	"strconv"
	"strings"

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
// Never splits a row across multiple lines; every emitted line's visible width is strictly <= HostWidth.
func (e *Emitter) Emit(ir layout.LayoutIR, theme config.ThemeSpec, widthBudget int) ([]byte, error) {
	if ir.HostWidth < 0 || widthBudget < 0 {
		return nil, nil
	}
	if theme.Colors == (config.ColorPalette{}) {
		theme.Colors = config.DefaultTheme().Colors
	}
	ascii := strings.EqualFold(theme.Icons, "ascii")
	ellipsis := "…"
	if ascii {
		ellipsis = "."
	}
	noColor := ir.NoColor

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

	padL := ir.PaddingLeft
	if padL < 0 {
		padL = 0
	}
	contentWidth := ir.ContentWidth
	if contentWidth == 0 && widthBudget > 0 {
		contentWidth = widthBudget
	}
	hostLimit := ir.HostWidth
	if hostLimit == 0 && widthBudget > 0 {
		hostLimit = widthBudget
	}
	if hostLimit > 0 && padL > hostLimit {
		padL = 0
	}
	if hostLimit > 0 && contentWidth > hostLimit-padL {
		contentWidth = hostLimit - padL
	}
	indent := strings.Repeat(" ", padL)

	alignMode := ir.AlignMode
	if alignMode != "flow" {
		alignMode = "between"
	}

	var blocks []string
	for _, row := range ir.Rows {
		leftSpans := joinSegments(row.Left, sep, ascii)
		rightSpans := joinSegments(row.Right, sep, ascii)
		if len(leftSpans) == 0 && len(rightSpans) == 0 {
			continue
		}

		rowMinGap := row.MinGap
		if rowMinGap <= 0 {
			rowMinGap = ir.MinGap
		}
		if rowMinGap <= 0 {
			rowMinGap = config.DefaultMinGap
		}

		var rendered string
		switch {
		case len(rightSpans) == 0:
			rendered = renderSpansFit(leftSpans, theme, contentWidth, noColor, ellipsis)
		case len(leftSpans) == 0:
			rightW := measureSpans(rightSpans)
			if alignMode != "flow" && contentWidth > 0 && rightW < contentWidth {
				rendered = strings.Repeat(" ", contentWidth-rightW) + renderSpansFit(rightSpans, theme, contentWidth, noColor, ellipsis)
			} else {
				rendered = renderSpansFit(rightSpans, theme, contentWidth, noColor, ellipsis)
			}
		case alignMode == "flow":
			combined := make([]layout.Span, 0, len(leftSpans)+1+len(rightSpans))
			combined = append(combined, leftSpans...)
			if sep != "" {
				combined = append(combined, layout.Span{Kind: layout.SpanText, Text: sep, Role: layout.RoleSeparator})
			}
			combined = append(combined, rightSpans...)
			rendered = renderSpansFit(combined, theme, contentWidth, noColor, ellipsis)
		default: // "between"
			leftW := measureSpans(leftSpans)
			rightW := measureSpans(rightSpans)
			if contentWidth <= 0 {
				rendered = renderSpans(leftSpans, theme, noColor) + strings.Repeat(" ", rowMinGap) + renderSpans(rightSpans, theme, noColor)
			} else if leftW+rightW+1 <= contentWidth {
				gap := contentWidth - leftW - rightW
				rendered = renderSpans(leftSpans, theme, noColor) + strings.Repeat(" ", gap) + renderSpans(rightSpans, theme, noColor)
			} else {
				// Single-line invariant: NEVER split an overflowing manual IR into two lines.
				combined := make([]layout.Span, 0, len(leftSpans)+1+len(rightSpans))
				combined = append(combined, leftSpans...)
				combined = append(combined, layout.Span{Kind: layout.SpanText, Text: " "})
				combined = append(combined, rightSpans...)
				rendered = renderSpansFit(combined, theme, contentWidth, noColor, ellipsis)
			}
		}

		line := enforceLineWidthGuard(indent+rendered, hostLimit, ellipsis)
		blocks = append(blocks, line)
	}

	effNoticeW := ir.ContentWidth
	if effNoticeW == 0 && widthBudget > 0 {
		effNoticeW = widthBudget
	}
	if hostLimit > 0 && effNoticeW > hostLimit-padL {
		effNoticeW = hostLimit - padL
	}
	if noticeLine := layout.FormatNoticeLine(ir.Notice, ascii, effNoticeW); noticeLine != "" {
		noticeSpans := []layout.Span{{
			Kind: layout.SpanText,
			Text: noticeLine,
			Role: layout.RoleWarn,
		}}
		line := enforceLineWidthGuard(indent+renderSpans(noticeSpans, theme, noColor), hostLimit, ellipsis)
		blocks = append(blocks, line)
	}

	if len(blocks) == 0 {
		return nil, nil
	}

	padTop := ir.PaddingTop
	if padTop < 0 {
		padTop = 0
	}
	rowGap := ir.RowGap
	if rowGap < 0 {
		rowGap = 0
	}

	outLines := make([]string, 0, padTop+len(blocks)+(len(blocks)-1)*rowGap)
	for i := 0; i < padTop; i++ {
		outLines = append(outLines, "")
	}
	for i, blk := range blocks {
		if i > 0 {
			for g := 0; g < rowGap; g++ {
				outLines = append(outLines, "")
			}
		}
		outLines = append(outLines, blk)
	}
	return []byte(strings.Join(outLines, "\n") + "\n"), nil
}

func enforceLineWidthGuard(line string, hostLimit int, ellipsis string) string {
	if hostLimit <= 0 {
		return line
	}
	plain := layout.SanitizeText(line)
	if layout.MeasureVisibleWidth(plain) <= hostLimit {
		return line
	}
	// Ultimate safety net: plain grapheme truncation guarantees visible width <= hostLimit and zero unclosed SGR.
	return layout.TruncateVisible(plain, hostLimit, ellipsis)
}

func joinSegments(segs []layout.SegmentNode, sep string, ascii bool) []layout.Span {
	var out []layout.Span
	var prevSeg layout.SegmentNode
	hasPrev := false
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
		if hasPrev {
			interSep := layout.InterSegmentSeparator(prevSeg, seg, sep, ascii)
			if interSep != "" {
				out = append(out, layout.Span{
					Kind: layout.SpanText,
					Text: interSep,
					Role: layout.RoleSeparator,
				})
			}
		}
		out = append(out, cleaned...)
		prevSeg = seg
		hasPrev = true
	}
	return out
}

func measureSpans(spans []layout.Span) int {
	total := 0
	for _, sp := range spans {
		total += layout.SpanVisibleWidth(sp)
	}
	return total
}

func renderSpansFit(spans []layout.Span, theme config.ThemeSpec, maxWidth int, noColor bool, ellipsis string) string {
	if maxWidth <= 0 || measureSpans(spans) <= maxWidth {
		return renderSpans(spans, theme, noColor)
	}
	if len(spans) == 1 {
		tr := layout.TruncateSpanToWidth(spans[0], maxWidth, ellipsis)
		if tr.Text == "" {
			return ""
		}
		return renderSpans([]layout.Span{tr}, theme, noColor)
	}

	var truncated []layout.Span
	rem := maxWidth
	for _, sp := range spans {
		if rem <= 0 {
			break
		}
		w := layout.SpanVisibleWidth(sp)
		if w <= rem {
			truncated = append(truncated, sp)
			rem -= w
			continue
		}
		tr := layout.TruncateSpanToWidth(sp, rem, ellipsis)
		if tr.Text != "" {
			truncated = append(truncated, tr)
		}
		break
	}
	if len(truncated) == 0 && len(spans) > 0 {
		tr := layout.TruncateSpanToWidth(spans[0], maxWidth, ellipsis)
		if tr.Text != "" {
			truncated = append(truncated, tr)
		}
	}
	return renderSpans(truncated, theme, noColor)
}

func renderSpans(spans []layout.Span, theme config.ThemeSpec, noColor bool) string {
	var b strings.Builder
	styled := false
	for _, sp := range spans {
		if sp.Text == "" {
			continue
		}
		url := ""
		if sp.Kind == layout.SpanLink && sp.URL != "" {
			url = SanitizeURL(sp.URL)
		}

		if url != "" {
			b.WriteString("\x1b]8;;")
			b.WriteString(url)
			b.WriteString("\x07")
		}

		if noColor {
			if sp.Capsule {
				b.WriteByte('[')
				b.WriteString(sp.Text)
				b.WriteByte(']')
			} else {
				b.WriteString(sp.Text)
			}
		} else {
			code := sgrForSpan(sp, theme)
			if code != "" {
				b.WriteString(code)
				styled = true
			}
			if sp.Capsule {
				b.WriteByte(' ')
				b.WriteString(sp.Text)
				b.WriteByte(' ')
			} else {
				b.WriteString(sp.Text)
			}
			if code != "" {
				b.WriteString(sgrReset)
			}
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

	var parts []string
	if sp.Bold || sp.Capsule {
		parts = append(parts, "1")
	}
	if fg != "" {
		parts = append(parts, fg)
	}
	if sp.Capsule {
		parts = append(parts, capsuleBgSGR(colorSpec))
	}
	if len(parts) == 0 {
		return ""
	}
	return "\x1b[" + strings.Join(parts, ";") + "m"
}

// capsuleBgSGR blends the span's TrueColor foreground at 16% alpha over the R5 capsule canvas (#0f131d)
// to produce a crisp subtle TrueColor background pill matching final-hud-v2-r5.html.
func capsuleBgSGR(colorSpec string) string {
	spec := strings.TrimSpace(strings.ToLower(colorSpec))
	if strings.HasPrefix(spec, "#") && len(spec) == 7 {
		r, err1 := strconv.ParseUint(spec[1:3], 16, 8)
		g, err2 := strconv.ParseUint(spec[3:5], 16, 8)
		b, err3 := strconv.ParseUint(spec[5:7], 16, 8)
		if err1 == nil && err2 == nil && err3 == nil {
			bgR := (15*84 + int(r)*16) / 100
			bgG := (19*84 + int(g)*16) / 100
			bgB := (29*84 + int(b)*16) / 100
			return fmt.Sprintf("48;2;%d;%d;%d", bgR, bgG, bgB)
		}
	}
	return "48;2;30;41;66"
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
