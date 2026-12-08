package hostjson

import (
	"strconv"
	"strings"
)

// Width limits shared by every host whose status-line command agent-hud spawns.
//
// The width budget is honoured by the ANSI emitter, which pads right-aligned rows out to the full
// budget with spaces. An absurd value therefore does not merely look wrong: it allocates a
// multi-megabyte string on every status refresh. A width can arrive from three places, and only
// one of them (a payload field) was ever capped, so COLUMNS stayed unbounded.
const (
	// DefaultWidth is the budget used when the host reports no width.
	DefaultWidth = 120
	// MinColumns is the smallest usable budget; anything narrower is clamped up to it.
	MinColumns = 20
	// MaxColumns caps a host- or environment-reported width. Real terminals are far narrower
	// than this, so the cap is invisible in practice and only a bogus value ever reaches it.
	MaxColumns = 1000
)

// WidthFromEnv derives the status-line width budget from COLUMNS minus horizPadding on each side.
// COLUMNS is consulted only when it is a positive integer; blank, non-numeric, zero and negative
// values fall back to DefaultWidth. The result is always within [MinColumns, MaxColumns].
func WidthFromEnv(env map[string]string, horizPadding int) int {
	if env != nil {
		if raw, ok := env["COLUMNS"]; ok {
			if cols, err := strconv.Atoi(strings.TrimSpace(raw)); err == nil && cols > 0 {
				return ClampWidth(cols - 2*horizPadding)
			}
		}
	}
	return ClampWidth(DefaultWidth - 2*horizPadding)
}

// ClampWidth bounds a width budget to [MinColumns, MaxColumns].
func ClampWidth(w int) int {
	if w < MinColumns {
		return MinColumns
	}
	if w > MaxColumns {
		return MaxColumns
	}
	return w
}
