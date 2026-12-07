package config

// ColorPalette defines semantic color tokens supporting ANSI 16 names, 256 indices, or #RRGGBB.
type ColorPalette struct {
	OK        string `json:"ok,omitempty"`
	Warn      string `json:"warn,omitempty"`
	Critical  string `json:"critical,omitempty"`
	Model     string `json:"model,omitempty"`
	Project   string `json:"project,omitempty"`
	Git       string `json:"git,omitempty"`
	Muted     string `json:"muted,omitempty"`
	Accent    string `json:"accent,omitempty"`
	Separator string `json:"separator,omitempty"`
	Number    string `json:"number,omitempty"`
}

// ThemeSpec controls icon sets, separators, and color slots.
type ThemeSpec struct {
	Icons     string       `json:"icons,omitempty"` // "nerd" | "unicode" | "ascii"
	Separator string       `json:"separator,omitempty"`
	Colors    ColorPalette `json:"colors,omitempty"`
}

// MetricDisplaySpec controls orthogonal value format and progress bar style.
type MetricDisplaySpec struct {
	ValueFormat    string `json:"valueFormat,omitempty"` // "percent" | "fraction" | "both" | "none"
	BarStyle       string `json:"barStyle,omitempty"`    // "none" | "bar" | "blocks"
	BarWidth       int    `json:"barWidth,omitempty"`
	NarrowBarWidth int    `json:"narrowBarWidth,omitempty"`
	BarFilled      string `json:"barFilled,omitempty"`
	BarEmpty       string `json:"barEmpty,omitempty"`
}

// MetricsConfig holds global default and per-module metric display overrides.
type MetricsConfig struct {
	Default MetricDisplaySpec            `json:"default,omitempty"`
	Modules map[string]MetricDisplaySpec `json:"modules,omitempty"`
}

// RowSpec defines a 2D row with left-aligned and right-aligned segment IDs.
type RowSpec struct {
	Left  []string `json:"left,omitempty"`
	Right []string `json:"right,omitempty"`
}

// NarrowSpec configures narrow viewport overrides below Breakpoint columns.
type NarrowSpec struct {
	Breakpoint   int       `json:"breakpoint,omitempty"`
	Rows         []RowSpec `json:"rows,omitempty"`
	HideSegments []string  `json:"hideSegments,omitempty"`
}

// LayoutSpec configures rows, narrow fallback, and horizontal padding.
type LayoutSpec struct {
	Rows              []RowSpec  `json:"rows,omitempty"`
	Narrow            NarrowSpec `json:"narrow,omitempty"`
	HorizontalPadding int        `json:"horizontalPadding,omitempty"`
}

// ThresholdPair holds warning and critical percentage boundaries.
type ThresholdPair struct {
	Warn     float64 `json:"warn,omitempty"`
	Critical float64 `json:"critical,omitempty"`
}

// ThresholdsSpec configures warning and critical thresholds per module.
type ThresholdsSpec struct {
	Context ThresholdPair `json:"context,omitempty"`
	Quota   ThresholdPair `json:"quota,omitempty"`
	Memory  ThresholdPair `json:"memory,omitempty"`
}

// CostSpec configures currency and daily/weekly ledger display.
type CostSpec struct {
	Currency   string  `json:"currency,omitempty"` // "$" | "¥" | "both"
	FXRateCNY  float64 `json:"fxRateCNY,omitempty"`
	ShowDaily  *bool   `json:"showDaily,omitempty"`
	ShowWeekly *bool   `json:"showWeekly,omitempty"`
}

// CustomSegmentSpec defines a user-global custom command segment.
type CustomSegmentSpec struct {
	Command    string `json:"command,omitempty"`
	TimeoutMs  int    `json:"timeoutMs,omitempty"`
	CacheTTLMs int    `json:"cacheTTLMs,omitempty"`
	Label      string `json:"label,omitempty"`
}

// Profile is the configuration aggregate for agent-hud rendering.
type Profile struct {
	Schema         string                       `json:"$schema,omitempty"`
	Preset         string                       `json:"preset,omitempty"`
	Locale         string                       `json:"locale,omitempty"`
	HUDLocale      string                       `json:"hudLocale,omitempty"`
	Layout         LayoutSpec                   `json:"layout,omitempty"`
	Metrics        MetricsConfig                `json:"metrics,omitempty"`
	Theme          ThemeSpec                    `json:"theme,omitempty"`
	Thresholds     ThresholdsSpec               `json:"thresholds,omitempty"`
	Cost           CostSpec                     `json:"cost,omitempty"`
	CustomSegments map[string]CustomSegmentSpec `json:"customSegments,omitempty"`
	HostOverrides  map[string]*Profile          `json:"hostOverrides,omitempty"`
}

// DefaultTheme returns the default ANSI 16-color semantic theme.
func DefaultTheme() ThemeSpec {
	return ThemeSpec{
		Icons:     "unicode",
		Separator: " │ ",
		Colors: ColorPalette{
			OK:        "bright_green",
			Warn:      "bright_yellow",
			Critical:  "bright_red",
			Model:     "bright_blue",
			Project:   "cyan",
			Git:       "magenta",
			Muted:     "bright_black",
			Accent:    "bright_cyan",
			Separator: "bright_black",
			Number:    "bright_white",
		},
	}
}

// DefaultThresholds returns default context (60/85) and quota (60/90) thresholds.
func DefaultThresholds() ThresholdsSpec {
	return ThresholdsSpec{
		Context: ThresholdPair{Warn: 60, Critical: 85},
		Quota:   ThresholdPair{Warn: 60, Critical: 90},
		Memory:  ThresholdPair{Warn: 75, Critical: 90},
	}
}
