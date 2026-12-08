package layout

import (
	"strings"

	"github.com/FlameMida/agent-hud/internal/domain/config"
	"github.com/FlameMida/agent-hud/internal/domain/hud"
)

// Builder constructs an emitter-agnostic LayoutIR from CanonicalState and Profile.
type Builder struct {
	tr Translator
}

// NewBuilder constructs a layout Builder with an optional Translator.
func NewBuilder(tr Translator) *Builder {
	return &Builder{tr: tr}
}

// Build lays out segments into rows according to profile and terminal width budget.
func (b *Builder) Build(state hud.CanonicalState, profile config.Profile, widthBudget int) LayoutIR {
	effProfile := profile.WithHostOverride(state.HostID)
	theme := effProfile.EffectiveTheme()
	thresholds := effProfile.EffectiveThresholds()
	narrow := effProfile.IsNarrow(widthBudget)
	ascii := strings.EqualFold(theme.Icons, "ascii")

	sep := theme.Separator
	if sep == "" {
		if ascii {
			sep = " | "
		} else {
			sep = " │ "
		}
	}
	ellipsis := "…"
	if ascii {
		ellipsis = "."
	}

	rc := renderCtx{
		state:      state,
		profile:    effProfile,
		theme:      theme,
		thresholds: thresholds,
		narrow:     narrow,
		ascii:      ascii,
		tr:         b.tr,
	}

	rowSpecs := effProfile.EffectiveRows(state.HostID, widthBudget)
	var rows []RowNode

	for _, rs := range rowSpecs {
		leftSegs := renderSegmentList(rs.Left, rc)
		rightSegs := renderSegmentList(rs.Right, rc)
		// Collapse completely empty rows.
		if len(leftSegs) == 0 && len(rightSegs) == 0 {
			continue
		}

		if widthBudget > 0 && len(leftSegs) > 0 && len(rightSegs) == 0 {
			if measureSegmentsWidth(leftSegs, sep) > widthBudget && !narrow {
				compactRC := rc
				compactRC.compact = true
				cLeft := renderSegmentList(rs.Left, compactRC)
				if measureSegmentsWidth(cLeft, sep) <= widthBudget {
					leftSegs = cLeft
				}
			}
		}

		if widthBudget > 0 && len(leftSegs) > 0 && len(rightSegs) > 0 {
			leftW := measureSegmentsWidth(leftSegs, sep)
			rightW := measureSegmentsWidth(rightSegs, sep)
			if leftW+1+rightW > widthBudget {
				if narrow {
					// Below narrow breakpoint: stack left and right onto separate rows.
					rows = append(rows, RowNode{Left: leftSegs})
					rows = append(rows, RowNode{Left: rightSegs})
					continue
				}
				// Wide viewport: try compacting secondary details on left first so the preset row count stays intact.
				compactRC := rc
				compactRC.compact = true
				cLeft := renderSegmentList(rs.Left, compactRC)
				cLeftW := measureSegmentsWidth(cLeft, sep)
				if cLeftW+1+rightW <= widthBudget {
					leftSegs = cLeft
				} else {
					// Also try compacting right (e.g. omitting Today parenthetical) if needed.
					cRight := renderSegmentList(rs.Right, compactRC)
					cRightW := measureSegmentsWidth(cRight, sep)
					if cLeftW+1+cRightW <= widthBudget {
						leftSegs = cLeft
						rightSegs = cRight
					} else if leftBudget := widthBudget - 1 - cRightW; leftBudget >= 20 {
						leftSegs = truncateSegmentsToWidth(cLeft, sep, leftBudget, ellipsis)
						rightSegs = cRight
					} else {
						rows = append(rows, RowNode{Left: cLeft})
						rows = append(rows, RowNode{Left: cRight})
						continue
					}
				}
			}
		}

		rows = append(rows, RowNode{
			Left:  leftSegs,
			Right: rightSegs,
		})
	}

	hostVersion := ""
	if state.Session != nil {
		hostVersion = strings.TrimSpace(state.Session.HostVersion)
	}

	return LayoutIR{
		Rows:        rows,
		Separator:   sep,
		HostVersion: hostVersion,
	}
}

func renderSegmentList(ids []string, rc renderCtx) []SegmentNode {
	var segs []SegmentNode
	for _, id := range ids {
		if seg, ok := renderSegment(id, rc); ok {
			segs = append(segs, seg)
		}
	}
	return segs
}

func measureSegmentsWidth(segs []SegmentNode, sep string) int {
	if len(segs) == 0 {
		return 0
	}
	sepW := MeasureVisibleWidth(sep)
	total := 0
	for i, seg := range segs {
		if i > 0 {
			total += sepW
		}
		for _, sp := range seg.Spans {
			total += MeasureVisibleWidth(sp.Text)
		}
	}
	return total
}

func truncateSegmentsToWidth(segs []SegmentNode, sep string, maxWidth int, ellipsis string) []SegmentNode {
	if maxWidth <= 0 || len(segs) == 0 {
		return nil
	}
	if measureSegmentsWidth(segs, sep) <= maxWidth {
		return segs
	}

	ellW := MeasureVisibleWidth(ellipsis)
	budget := maxWidth - ellW
	if budget < 0 {
		budget = 0
	}
	sepW := MeasureVisibleWidth(sep)

	var out []SegmentNode
	used := 0
	for i, seg := range segs {
		if i > 0 {
			if used+sepW > budget {
				break
			}
			used += sepW
		}
		segW := 0
		for _, sp := range seg.Spans {
			segW += MeasureVisibleWidth(sp.Text)
		}
		if used+segW <= budget {
			out = append(out, seg)
			used += segW
			continue
		}
		// Partially include this segment up to remaining budget.
		rem := budget - used
		var partSpans []Span
		for _, sp := range seg.Spans {
			if rem <= 0 {
				break
			}
			w := MeasureVisibleWidth(sp.Text)
			if w <= rem {
				partSpans = append(partSpans, sp)
				rem -= w
				continue
			}
			t := TruncateVisible(sp.Text, rem, "")
			if t != "" {
				cp := sp
				cp.Text = t
				partSpans = append(partSpans, cp)
			}
			break
		}
		if len(partSpans) > 0 {
			partSpans = append(partSpans, Span{Kind: SpanText, Text: ellipsis, Role: RoleMuted})
			out = append(out, SegmentNode{ID: seg.ID, Spans: partSpans})
		} else if len(out) > 0 {
			last := &out[len(out)-1]
			last.Spans = append(last.Spans, Span{Kind: SpanText, Text: ellipsis, Role: RoleMuted})
		}
		return out
	}
	return out
}
