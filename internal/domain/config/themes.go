package config

import "strings"

const (
	colorSlotOK uint16 = 1 << iota
	colorSlotWarn
	colorSlotCritical
	colorSlotModel
	colorSlotProject
	colorSlotGit
	colorSlotMuted
	colorSlotAccent
	colorSlotSeparator
	colorSlotNumber
)

// ColorOverrideMask tracks which of the 10 semantic color slots were explicitly overridden
// by configuration. It is a comparable value type with zero dependency on domain/layout.
type ColorOverrideMask struct {
	bits uint16
}

func colorSlotBit(slot string) uint16 {
	switch strings.ToLower(strings.TrimSpace(slot)) {
	case "ok":
		return colorSlotOK
	case "warn":
		return colorSlotWarn
	case "critical":
		return colorSlotCritical
	case "model":
		return colorSlotModel
	case "project":
		return colorSlotProject
	case "git":
		return colorSlotGit
	case "muted":
		return colorSlotMuted
	case "accent":
		return colorSlotAccent
	case "separator":
		return colorSlotSeparator
	case "number":
		return colorSlotNumber
	default:
		return 0
	}
}

// Has reports whether the named semantic color slot was explicitly overridden.
func (m ColorOverrideMask) Has(slot string) bool {
	bit := colorSlotBit(slot)
	return bit != 0 && (m.bits&bit) != 0
}

// Set marks the named semantic color slot as explicitly overridden.
func (m *ColorOverrideMask) Set(slot string) {
	if bit := colorSlotBit(slot); bit != 0 {
		m.bits |= bit
	}
}

// Any reports whether at least one color slot was explicitly overridden.
func (m ColorOverrideMask) Any() bool {
	return m.bits != 0
}

// ThemeNames returns the canonical ordered list of the 6 built-in TrueColor theme names.
func ThemeNames() []string {
	return []string{
		"default",
		"tokyo-night",
		"catppuccin-mocha",
		"nord",
		"minimal-mono",
		"capsule",
	}
}

// ThemePreset returns a built-in Material 3 TrueColor theme preset by canonical name.
// All built-in themes keep default full-height progress bars (█░) and double-space separators ("  "),
// with the empty progress rail reusing the Separator color slot.
func ThemePreset(name string) (ThemeSpec, bool) {
	switch name {
	case "default":
		return ThemeSpec{
			Name:      "default",
			Icons:     "unicode",
			Separator: "  ",
			Colors: ColorPalette{
				OK:        "#9ece6a",
				Warn:      "#e0af68",
				Critical:  "#f7768e",
				Model:     "#7aa2f7",
				Project:   "#73daca",
				Git:       "#bb9af7",
				Muted:     "#8b95b5",
				Accent:    "#7dcfff",
				Separator: "#454e6b",
				Number:    "#eef2ff",
			},
		}, true
	case "tokyo-night":
		return ThemeSpec{
			Name:      "tokyo-night",
			Icons:     "unicode",
			Separator: "  ",
			Colors: ColorPalette{
				OK:        "#9ece6a",
				Warn:      "#e0af68",
				Critical:  "#f7768e",
				Model:     "#7aa2f7",
				Project:   "#7dcfff",
				Git:       "#bb9af7",
				Muted:     "#787c99",
				Accent:    "#2ac3de",
				Separator: "#3b4261",
				Number:    "#c0caf5",
			},
		}, true
	case "catppuccin-mocha":
		return ThemeSpec{
			Name:      "catppuccin-mocha",
			Icons:     "unicode",
			Separator: "  ",
			Colors: ColorPalette{
				OK:        "#a6e3a1",
				Warn:      "#f9e2af",
				Critical:  "#f38ba8",
				Model:     "#cba6f7",
				Project:   "#94e2d5",
				Git:       "#f5c2e7",
				Muted:     "#9399b2",
				Accent:    "#89dceb",
				Separator: "#45475a",
				Number:    "#cdd6f4",
			},
		}, true
	case "nord":
		return ThemeSpec{
			Name:      "nord",
			Icons:     "unicode",
			Separator: "  ",
			Colors: ColorPalette{
				OK:        "#a3be8c",
				Warn:      "#ebcb8b",
				Critical:  "#bf616a",
				Model:     "#81a1c1",
				Project:   "#8fbcbb",
				Git:       "#b48ead",
				Muted:     "#8891a6",
				Accent:    "#88c0d0",
				Separator: "#4c566a",
				Number:    "#eceff4",
			},
		}, true
	case "minimal-mono":
		return ThemeSpec{
			Name:      "minimal-mono",
			Icons:     "unicode",
			Separator: "  ",
			Colors: ColorPalette{
				OK:        "#9ece6a",
				Warn:      "#e0af68",
				Critical:  "#f7768e",
				Model:     "#eceff4",
				Project:   "#a9b1c3",
				Git:       "#939bb0",
				Muted:     "#6e7688",
				Accent:    "#d4d8e2",
				Separator: "#3a3f4b",
				Number:    "#e2e6f0",
			},
		}, true
	case "capsule":
		return ThemeSpec{
			Name:      "capsule",
			Icons:     "unicode",
			Separator: "  ",
			Colors: ColorPalette{
				OK:        "#9ece6a",
				Warn:      "#f2c16b",
				Critical:  "#ff7a93",
				Model:     "#9ab8ff",
				Project:   "#73daca",
				Git:       "#c9a8ff",
				Muted:     "#7c87a6",
				Accent:    "#7dcfff",
				Separator: "#3a4563",
				Number:    "#eef2ff",
			},
			Capsule: true,
		}, true
	default:
		return ThemeSpec{}, false
	}
}
