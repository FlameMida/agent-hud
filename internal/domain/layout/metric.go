package layout

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/FlameMida/agent-hud/internal/domain/config"
	"github.com/FlameMida/agent-hud/internal/domain/hud"
)

// FormatMetric formats a ratio/capacity metric along orthogonal valueFormat x barStyle dimensions.
// When HasLimit is false, fraction/both automatically fall back to percent (or LeftText if no pct).
func FormatMetric(ratio hud.MetricRatio, spec config.MetricDisplaySpec, narrow bool, asciiIcons bool) MetricNode {
	return formatMetricEx(ratio, spec, narrow, narrow, asciiIcons)
}

func formatMetricEx(ratio hud.MetricRatio, spec config.MetricDisplaySpec, compactBars, omitExtra, asciiIcons bool) MetricNode {
	valFmt := strings.ToLower(strings.TrimSpace(spec.ValueFormat))
	if valFmt == "" {
		valFmt = "both"
	}
	barStyle := strings.ToLower(strings.TrimSpace(spec.BarStyle))
	if barStyle == "" {
		barStyle = "bar"
	}

	pct := ratio.UsedPct
	hasPct := ratio.HasPct
	if !hasPct && !ratio.UsedUnknown && ratio.HasLimit && ratio.Limit > 0 {
		pct = float64(ratio.Used) * 100.0 / float64(ratio.Limit)
		hasPct = true
	}
	if ratio.UsedUnknown && !hasPct {
		pct = 0
	}
	if pct < 0 || math.IsNaN(pct) || math.IsInf(pct, 0) {
		pct = 0
	}
	if pct > 100 {
		pct = 100
	}

	var node MetricNode
	var filledPart, emptyPart string

	// 1. Progress bar dimension (none | bar | blocks | squares)
	if barStyle != "none" {
		cells := spec.BarWidth
		if cells <= 0 {
			cells = 8
		}
		if compactBars {
			narrowCells := spec.NarrowBarWidth
			if narrowCells <= 0 {
				narrowCells = 5
			}
			// Monotonic shrink: compact/narrow bars never expand wider than wide barWidth.
			if narrowCells < cells {
				cells = narrowCells
			}
		}
		filledChar, emptyChar := barGlyphs(barStyle, spec.BarFilled, spec.BarEmpty, asciiIcons)
		filled := int(math.Round((pct / 100.0) * float64(cells)))
		if filled < 0 {
			filled = 0
		}
		if filled > cells {
			filled = cells
		}
		filledPart = strings.Repeat(filledChar, filled)
		emptyPart = strings.Repeat(emptyChar, cells-filled)
		node.BarText = filledPart + emptyPart
	}

	// 2. Numeric value dimension (percent | fraction | both | none)
	hasLimit := ratio.HasLimit && ratio.Limit > 0
	hasFrac := hasLimit && !ratio.UsedUnknown
	unknownState := ratio.UsedUnknown && !hasPct
	estPrefix := ""
	if ratio.Estimated && !unknownState {
		estPrefix = "~"
	}
	pctStr := estPrefix + fmt.Sprintf("%.0f%%", math.Round(pct))
	fracStr := ""
	if hasFrac {
		fracStr = estPrefix + FormatCompactCount(ratio.Used) + "/" + FormatCompactCount(ratio.Limit)
	}

	switch valFmt {
	case "none":
		// Pure bar without numeric value.
	case "percent":
		if unknownState {
			if ratio.LeftText != "" {
				node.ValueText = ratio.LeftText
			} else {
				node.ValueText = "?"
			}
		} else if hasPct {
			node.ValueText = pctStr
		} else if ratio.LeftText != "" {
			node.ValueText = ratio.LeftText
		} else {
			node.ValueText = pctStr
		}
	case "fraction":
		if unknownState {
			if hasLimit {
				node.ValueText = "?/" + FormatCompactCount(ratio.Limit)
			} else {
				node.ValueText = "?"
			}
		} else if hasFrac {
			node.ValueText = fracStr
		} else if hasPct {
			node.ValueText = pctStr
		} else if ratio.LeftText != "" {
			node.ValueText = ratio.LeftText
		} else {
			node.ValueText = pctStr
		}
	case "both":
		if unknownState {
			node.ValueText = "?"
			if hasLimit && !omitExtra {
				node.ExtraText = "?/" + FormatCompactCount(ratio.Limit)
			}
		} else if hasFrac {
			node.ValueText = pctStr
			if !omitExtra {
				node.ExtraText = fracStr
			}
		} else if hasPct {
			node.ValueText = pctStr
		} else if ratio.LeftText != "" {
			node.ValueText = ratio.LeftText
		} else {
			node.ValueText = pctStr
		}
	default:
		if unknownState {
			node.ValueText = "?"
		} else {
			node.ValueText = pctStr
		}
	}

	// 3. Build structured spans: filled cells inherit semantic metric role via ApplyRole,
	//    while empty cells use RoleSeparator (muted track) for crisp two-tone zero-offset bars.
	if filledPart != "" {
		node.Spans = append(node.Spans, Span{Kind: SpanBar, Text: filledPart})
	}
	if emptyPart != "" {
		node.Spans = append(node.Spans, Span{Kind: SpanBar, Text: emptyPart, Role: RoleSeparator})
	}
	if node.ValueText != "" {
		if len(node.Spans) > 0 {
			node.Spans = append(node.Spans, Span{Kind: SpanText, Text: " "})
		}
		node.Spans = append(node.Spans, Span{Kind: SpanText, Text: node.ValueText})
	}
	if node.ExtraText != "" {
		if len(node.Spans) > 0 {
			node.Spans = append(node.Spans, Span{Kind: SpanText, Text: " "})
		}
		node.Spans = append(node.Spans, Span{Kind: SpanText, Text: node.ExtraText, Role: RoleMuted})
	}
	return node
}

// String returns the plain formatted metric text.
func (m MetricNode) String() string {
	var parts []string
	if m.BarText != "" {
		parts = append(parts, m.BarText)
	}
	if m.ValueText != "" {
		parts = append(parts, m.ValueText)
	}
	if m.ExtraText != "" {
		parts = append(parts, m.ExtraText)
	}
	return strings.Join(parts, " ")
}

// ApplyRole returns spans colored with the given semantic role (preserving muted extra text).
func (m MetricNode) ApplyRole(role ColorRole) []Span {
	out := make([]Span, len(m.Spans))
	for i, sp := range m.Spans {
		if sp.Role == "" && sp.Text != " " {
			sp.Role = role
		}
		out[i] = sp
	}
	return out
}

func barGlyphs(barStyle, customFilled, customEmpty string, asciiIcons bool) (string, string) {
	if asciiIcons {
		return "#", "-"
	}
	if customFilled != "" && customEmpty != "" {
		return customFilled, customEmpty
	}
	switch barStyle {
	case "blocks":
		return "▰", "▱"
	case "squares":
		return "■", "■"
	default:
		return "█", "░"
	}
}

// FormatCompactCount formats token/item counts like 0, 512, 100k, 142.5k, 1M.
// Exact binary-power capacities 1_048_576 (1 MiB) and 2_097_152 (2 MiB) format cleanly as "1M" and "2M".
func FormatCompactCount(n int64) string {
	if n < 0 {
		n = 0
	}
	switch {
	case n == 1_048_576:
		return "1M"
	case n == 2_097_152:
		return "2M"
	case n >= 1_000_000_000:
		return trimDecimal(float64(n)/1e9) + "B"
	case n >= 1_000_000:
		return trimDecimal(float64(n)/1e6) + "M"
	case n >= 1_000:
		return trimDecimal(float64(n)/1e3) + "k"
	default:
		return strconv.FormatInt(n, 10)
	}
}

func trimDecimal(v float64) string {
	s := fmt.Sprintf("%.1f", v)
	return strings.TrimSuffix(s, ".0")
}
