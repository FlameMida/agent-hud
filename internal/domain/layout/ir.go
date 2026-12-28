package layout

import (
	"strings"

	"github.com/rivo/uniseg"
)

// ColorRole identifies a semantic color slot in LayoutIR without terminal escape codes.
type ColorRole string

const (
	RoleDefault   ColorRole = ""
	RoleOK        ColorRole = "ok"
	RoleWarn      ColorRole = "warn"
	RoleCritical  ColorRole = "critical"
	RoleModel     ColorRole = "model"
	RoleProject   ColorRole = "project"
	RoleGit       ColorRole = "git"
	RoleMuted     ColorRole = "muted"
	RoleAccent    ColorRole = "accent"
	RoleSeparator ColorRole = "separator"
	RoleNumber    ColorRole = "number"
)

// SpanKind classifies an atomic layout node for downstream emitters (ANSI or UiTree).
type SpanKind string

const (
	SpanText  SpanKind = "text"
	SpanBadge SpanKind = "badge"
	SpanBar   SpanKind = "bar"
	SpanLink  SpanKind = "link"
)

// Span is a styled leaf element inside a SegmentNode.
type Span struct {
	Kind    SpanKind
	Text    string
	Role    ColorRole
	Bold    bool
	URL     string
	Capsule bool
}

// SpanVisibleWidth returns the terminal column width occupied by sp, accounting for the
// +2 horizontal padding columns added when sp.Capsule is enabled on non-empty text.
func SpanVisibleWidth(sp Span) int {
	w := MeasureVisibleWidth(sp.Text)
	if sp.Capsule && w > 0 {
		return w + 2
	}
	return w
}

// TruncateSpanToWidth truncates sp to fit strictly within maxCols columns using the unified
// 1..4 column capsule boundary rules and 1-column deterministic grapheme truncation shared by
// Builder and ANSI Emitter.
func TruncateSpanToWidth(sp Span, maxCols int, ellipsis string) Span {
	if maxCols <= 0 || sp.Text == "" {
		sp.Text = ""
		sp.Capsule = false
		return sp
	}
	textW := MeasureVisibleWidth(sp.Text)
	if sp.Capsule {
		if textW+2 <= maxCols {
			return sp
		}
		if maxCols >= 4 {
			firstW := firstGraphemeWidth(sp.Text)
			ellW := MeasureVisibleWidth(ellipsis)
			if firstW > 0 && firstW+ellW+2 <= maxCols {
				sp.Text = TruncateVisible(sp.Text, maxCols-2, ellipsis)
				return sp
			}
		}
		sp.Capsule = false
	}
	if textW <= maxCols {
		return sp
	}
	sp.Text = TruncateVisible(sp.Text, maxCols, ellipsis)
	return sp
}

func firstGraphemeWidth(s string) int {
	g := uniseg.NewGraphemes(s)
	if g.Next() {
		return g.Width()
	}
	return 0
}

// SegmentNode represents a single rendered HUD module.
type SegmentNode struct {
	ID           string
	Spans        []Span
	CompactGroup string
}

// InterSegmentSeparator returns the single authoritative separator between two adjacent
// segments on the same side of a row. Adjacent segments sharing a non-empty CompactGroup
// use the muted dot separator (" · " in Unicode, " . " in ASCII); all other pairs use mainSep.
func InterSegmentSeparator(prev, next SegmentNode, mainSep string, ascii bool) string {
	if prev.CompactGroup != "" && prev.CompactGroup == next.CompactGroup {
		if ascii {
			return " . "
		}
		return " · "
	}
	return mainSep
}

// MetricNode represents the formatted output of a ratio/capacity metric.
type MetricNode struct {
	BarText   string
	ValueText string
	ExtraText string
	Spans     []Span
}

// RowRole identifies the semantic role of a body row for priority-aware vertical budgeting.
type RowRole string

const (
	RowRoleIdentity       RowRole = "identity"
	RowRoleMetrics        RowRole = "metrics"
	RowRolePrimaryQuota   RowRole = "primary_quota"
	RowRoleSecondaryQuota RowRole = "secondary_quota"
	RowRoleActivity       RowRole = "activity"
	RowRoleBottom         RowRole = "bottom"
)

// RowNode represents a horizontal line split into left- and right-aligned segments.
type RowNode struct {
	Left   []SegmentNode
	Right  []SegmentNode
	MinGap int
	Role   RowRole
}

// LayoutIR is the emitter-agnostic intermediate layout tree.
type LayoutIR struct {
	Rows         []RowNode
	Notice       string
	Separator    string
	HostVersion  string
	HostWidth    int
	ContentWidth int
	PaddingLeft  int
	PaddingRight int
	PaddingTop   int
	RowGap       int
	AlignMode    string
	MinGap       int
	NoColor      bool
}

// FormatNoticeLine sanitizes rawNotice, prepends the warning prefix ("⚠ " or "! " in ASCII mode),
// and clips to maxCols (when maxCols > 0) using the shared TruncateVisible rules.
// Returns "" if rawNotice is empty/whitespace after sanitization or maxCols < 0.
func FormatNoticeLine(rawNotice string, ascii bool, maxCols int) string {
	if maxCols < 0 {
		return ""
	}
	cleaned := strings.TrimSpace(SanitizeText(rawNotice))
	if cleaned == "" {
		return ""
	}
	prefix := "⚠ "
	ell := "…"
	if ascii {
		prefix = "! "
		ell = "."
	}
	line := prefix + cleaned
	if maxCols > 0 {
		return TruncateVisible(line, maxCols, ell)
	}
	return line
}
