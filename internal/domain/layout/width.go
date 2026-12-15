package layout

import (
	"strings"

	"github.com/rivo/uniseg"
)

// Translator provides localized strings for UI diagnostics and HUD short labels.
type Translator interface {
	Text(locale, key string, data map[string]any) string
	HUD(locale, hudLocale, key string, data map[string]any) string
	ResolveLocale(configured string, env map[string]string) string
}

// MeasureVisibleWidth computes terminal column width using Unicode grapheme clusters
// and East Asian Width (CJK/Japanese/Korean/double-wide Emoji count as 2 columns).
func MeasureVisibleWidth(s string) int {
	if s == "" {
		return 0
	}
	g := uniseg.NewGraphemes(s)
	w := 0
	for g.Next() {
		w += g.Width()
	}
	return w
}

// TruncateVisible truncates s at Unicode grapheme boundaries so the result never exceeds maxCols.
// When ellW >= maxCols (including maxCols == 1), it retains any leading grapheme that fits,
// or falls back to ellipsis (when ellW <= maxCols) so double-wide leading graphemes never collapse to "".
func TruncateVisible(s string, maxCols int, ellipsis string) string {
	if maxCols <= 0 || s == "" {
		return ""
	}
	if MeasureVisibleWidth(s) <= maxCols {
		return s
	}
	ellW := MeasureVisibleWidth(ellipsis)
	if ellW >= maxCols {
		if raw := truncateRaw(s, maxCols); raw != "" {
			return raw
		}
		if ellW <= maxCols {
			return ellipsis
		}
		return ""
	}
	return truncateRaw(s, maxCols-ellW) + ellipsis
}

func truncateRaw(s string, maxCols int) string {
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
