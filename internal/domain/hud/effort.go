package hud

import "strings"

// EffortState distinguishes unset/default, explicitly enabled effort token, and explicitly disabled thinking/effort.
type EffortState int

const (
	// EffortUnset indicates no explicit effort was configured (or auto/default), allowing fallback to lower tiers.
	EffortUnset EffortState = iota
	// EffortSet indicates a concrete non-disabled effort level was resolved.
	EffortSet
	// EffortDisabled indicates effort/thinking was explicitly turned off, immediately halting lower-tier fallback.
	EffortDisabled
)

// ResolveEffortToken normalizes a raw effort/thinking token into its 3-state classification and lowercase canonical value.
func ResolveEffortToken(raw string) (EffortState, string) {
	s := strings.ToLower(strings.TrimSpace(raw))
	switch s {
	case "", "auto", "default":
		return EffortUnset, ""
	case "off", "none", "disabled", "false", "0":
		return EffortDisabled, ""
	case "extra_high", "extra-high":
		return EffortSet, "xhigh"
	case "med":
		return EffortSet, "medium"
	default:
		return EffortSet, s
	}
}
