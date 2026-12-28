package config

import (
	"fmt"
	"strings"
)

func boolPtr(v bool) *bool { return &v }

// PresetProfile returns one of the four built-in presets: full, compact, minimal, zen.
func PresetProfile(preset string) (Profile, error) {
	name := strings.ToLower(strings.TrimSpace(preset))
	if name == "" {
		name = "full"
	}

	base := Profile{
		Preset:               name,
		Locale:               "auto",
		HUDLocale:            "inherit",
		ProvenanceResolved:   true,
		ExplicitWideRows:     false,
		ExplicitNarrowRows:   false,
		ExplicitHideSegments: false,
		Metrics: MetricsConfig{
			Default: DefaultMetricDisplaySpec(),
		},
		Theme:      ThemeSpec{Icons: "unicode"},
		Thresholds: DefaultThresholds(),
		Cost: CostSpec{
			Currency:   "$",
			FXRateCNY:  7.2,
			ShowDaily:  boolPtr(true),
			ShowWeekly: boolPtr(false),
		},
	}

	switch name {
	case "full":
		base.Layout = LayoutSpec{
			Rows: []RowSpec{
				{
					Left:  []string{"status", "model", "project", "git"},
					Right: []string{"duration", "cost"},
				},
				{
					Left:  []string{"context", "cache", "tokens"},
					Right: []string{"quota:primary"},
				},
				{
					Left:  []string{"tools", "agents", "tasks"},
					Right: []string{"quota:secondary"},
				},
				{
					Left:  []string{"mcp", "environment"},
					Right: []string{"sandbox", "speed"},
				},
			},
			Narrow: NarrowSpec{
				Breakpoint: DefaultNarrowBreakpoint,
				Rows: []RowSpec{
					{
						Left:  []string{"status", "model"},
						Right: []string{"duration", "cost"},
					},
					{
						Left:  []string{"project", "git"},
						Right: []string{"context"},
					},
					{
						Left:  []string{"cache", "tokens"},
						Right: []string{"quota:primary"},
					},
					{
						Left:  []string{"tools", "agents", "tasks"},
						Right: []string{"quota:secondary"},
					},
					{
						Left:  []string{"mcp", "environment"},
						Right: []string{"sandbox", "speed"},
					},
				},
				HideSegments: []string{"environment", "session"},
			},
		}
		return base, nil

	case "compact":
		base.Layout = LayoutSpec{
			Rows: []RowSpec{
				{
					Left:  []string{"status", "model", "project", "git"},
					Right: []string{"duration", "cost"},
				},
				{
					Left:  []string{"context", "cache"},
					Right: []string{"quota:primary"},
				},
			},
			Narrow: NarrowSpec{
				Breakpoint: DefaultNarrowBreakpoint,
				Rows: []RowSpec{
					{
						Left:  []string{"status", "model"},
						Right: []string{"duration", "cost"},
					},
					{
						Left:  []string{"project", "git"},
						Right: []string{"context"},
					},
					{
						Left:  []string{"quota:primary"},
						Right: []string{"speed"},
					},
				},
				HideSegments: []string{"environment", "session"},
			},
		}
		return base, nil

	case "minimal":
		base.Layout = LayoutSpec{
			Rows: []RowSpec{
				{
					Left:  []string{"status", "model", "context", "project", "git"},
					Right: []string{"quota:primary", "cost"},
				},
			},
			Narrow: NarrowSpec{
				Breakpoint: DefaultNarrowBreakpoint,
				Rows: []RowSpec{
					{
						Left:  []string{"status", "model"},
						Right: []string{"context"},
					},
					{
						Left:  []string{"project", "git"},
						Right: []string{"quota:primary", "cost"},
					},
				},
			},
		}
		return base, nil

	case "zen":
		base.Layout = LayoutSpec{
			Rows: []RowSpec{
				{
					Left: []string{"status", "model", "context"},
				},
			},
			Narrow: NarrowSpec{
				Breakpoint: DefaultNarrowBreakpoint,
				Rows: []RowSpec{
					{
						Left:  []string{"status", "model"},
						Right: []string{"context"},
					},
				},
			},
		}
		return base, nil

	default:
		return Profile{}, fmt.Errorf("unknown preset %q (expected full, compact, minimal, or zen)", preset)
	}
}
