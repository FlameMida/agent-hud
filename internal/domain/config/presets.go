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
		Preset:    name,
		Locale:    "auto",
		HUDLocale: "inherit",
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
					Left:  []string{"status", "model", "context", "project", "git"},
					Right: []string{"duration", "cost"},
				},
				{
					Left:  []string{"quota", "cache", "tokens"},
					Right: []string{"speed"},
				},
				{
					Left:  []string{"tools", "agents", "tasks", "mcp"},
					Right: []string{"environment", "session"},
				},
			},
			Narrow: NarrowSpec{
				Breakpoint:   100,
				HideSegments: []string{"environment", "session"},
			},
		}
		return base, nil

	case "compact":
		base.Layout = LayoutSpec{
			Rows: []RowSpec{
				{
					Left:  []string{"status", "model", "context", "project", "git"},
					Right: []string{"cost", "duration"},
				},
				{
					Left: []string{"quota", "tools", "agents", "tasks"},
				},
			},
			Narrow: NarrowSpec{
				Breakpoint:   100,
				HideSegments: []string{"environment", "session"},
			},
		}
		return base, nil

	case "minimal":
		base.Layout = LayoutSpec{
			Rows: []RowSpec{
				{
					Left:  []string{"status", "model", "context", "project", "git"},
					Right: []string{"quota", "cost"},
				},
			},
			Narrow: NarrowSpec{
				Breakpoint: 100,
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
				Breakpoint: 100,
			},
		}
		return base, nil

	default:
		return Profile{}, fmt.Errorf("unknown preset %q (expected full, compact, minimal, or zen)", preset)
	}
}
