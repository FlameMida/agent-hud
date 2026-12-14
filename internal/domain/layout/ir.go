package layout

import "strings"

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
	Kind SpanKind
	Text string
	Role ColorRole
	Bold bool
	URL  string
}

// SegmentNode represents a single rendered HUD module.
type SegmentNode struct {
	ID    string
	Spans []Span
}

// MetricNode represents the formatted output of a ratio/capacity metric.
type MetricNode struct {
	BarText   string
	ValueText string
	ExtraText string
	Spans     []Span
}

// RowNode represents a horizontal line split into left- and right-aligned segments.
type RowNode struct {
	Left  []SegmentNode
	Right []SegmentNode
}

// LayoutIR is the emitter-agnostic intermediate layout tree.
type LayoutIR struct {
	Rows        []RowNode
	Notice      string
	Separator   string
	HostVersion string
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
