package config

import (
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
)

var validColorNames = map[string]struct{}{
	"default": {}, "black": {}, "red": {}, "green": {}, "yellow": {}, "blue": {},
	"magenta": {}, "cyan": {}, "white": {}, "gray": {}, "grey": {},
	"bright_black": {}, "bright_red": {}, "bright_green": {}, "bright_yellow": {},
	"bright_blue": {}, "bright_magenta": {}, "bright_cyan": {}, "bright_white": {},
}

// ValidateProfile validates a sparse Profile where zero values represent unset/inherited fields.
func ValidateProfile(p Profile, targetProject bool) error {
	return validateProfileRecursive(p, targetProject, false, "")
}

func validateProfileRecursive(p Profile, targetProject bool, inHostOverride bool, prefix string) error {
	if p.Preset != "" {
		switch p.Preset {
		case "full", "compact", "minimal", "zen":
		default:
			return fmt.Errorf("invalid %spreset %q (expected full, compact, minimal, or zen)", prefix, p.Preset)
		}
	}
	if p.Locale != "" && strings.TrimSpace(p.Locale) == "" {
		return fmt.Errorf("%slocale cannot be whitespace-only", prefix)
	}
	if p.HUDLocale != "" && strings.TrimSpace(p.HUDLocale) == "" {
		return fmt.Errorf("%shudLocale cannot be whitespace-only", prefix)
	}

	// Layout
	if p.Layout.HorizontalPadding < 0 || p.Layout.HorizontalPadding > 20 {
		return fmt.Errorf("%slayout.horizontalPadding must be integer 0..20", prefix)
	}
	if p.Layout.PaddingLeft != nil && (*p.Layout.PaddingLeft < 0 || *p.Layout.PaddingLeft > 20) {
		return fmt.Errorf("%slayout.paddingLeft must be integer 0..20", prefix)
	}
	if p.Layout.PaddingRight != nil && (*p.Layout.PaddingRight < 0 || *p.Layout.PaddingRight > 20) {
		return fmt.Errorf("%slayout.paddingRight must be integer 0..20", prefix)
	}
	if p.Layout.PaddingTop != nil && (*p.Layout.PaddingTop < 0 || *p.Layout.PaddingTop > 4) {
		return fmt.Errorf("%slayout.paddingTop must be integer 0..4", prefix)
	}
	if p.Layout.RowGap != nil && (*p.Layout.RowGap < 0 || *p.Layout.RowGap > 2) {
		return fmt.Errorf("%slayout.rowGap must be integer 0..2", prefix)
	}
	if p.Layout.AlignMode != "" {
		switch p.Layout.AlignMode {
		case "between", "flow":
		default:
			return fmt.Errorf("invalid %slayout.alignMode %q (expected between or flow)", prefix, p.Layout.AlignMode)
		}
	}
	if p.Layout.MinGap != nil && (*p.Layout.MinGap < 1 || *p.Layout.MinGap > 16) {
		return fmt.Errorf("%slayout.minGap must be integer 1..16", prefix)
	}
	if p.Layout.Path.Style != "" {
		switch p.Layout.Path.Style {
		case "basename", "tail", "fish", "full":
		default:
			return fmt.Errorf("invalid %slayout.path.style %q (expected basename, tail, fish, or full)", prefix, p.Layout.Path.Style)
		}
	}
	if p.Layout.Path.Depth != nil && (*p.Layout.Path.Depth < 1 || *p.Layout.Path.Depth > 10) {
		return fmt.Errorf("%slayout.path.depth must be integer 1..10", prefix)
	}
	if p.Layout.Path.MaxLength != nil && (*p.Layout.Path.MaxLength < 8 || *p.Layout.Path.MaxLength > 120) {
		return fmt.Errorf("%slayout.path.maxLength must be integer 8..120", prefix)
	}
	if p.Layout.Narrow.Breakpoint != 0 && (p.Layout.Narrow.Breakpoint < 40 || p.Layout.Narrow.Breakpoint > 300) {
		return fmt.Errorf("%slayout.narrow.breakpoint must be integer 40..300", prefix)
	}
	if err := validateRows(p.Layout.Rows, prefix+"layout.rows"); err != nil {
		return err
	}
	if err := validateRows(p.Layout.Narrow.Rows, prefix+"layout.narrow.rows"); err != nil {
		return err
	}

	// Metrics
	if err := validateMetricSpecSparse(p.Metrics.Default, prefix+"metrics.default"); err != nil {
		return err
	}
	if len(p.Metrics.Modules) > 0 {
		keys := make([]string, 0, len(p.Metrics.Modules))
		for k := range p.Metrics.Modules {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			if strings.TrimSpace(k) == "" {
				return fmt.Errorf("%smetrics.modules key cannot be empty", prefix)
			}
			if err := validateMetricSpecSparse(p.Metrics.Modules[k], prefix+"metrics.modules."+k); err != nil {
				return err
			}
		}
	}

	// Theme
	if p.Theme.Name != "" {
		if _, ok := ThemePreset(p.Theme.Name); !ok {
			return fmt.Errorf("invalid %stheme.name %q (expected %s)", prefix, p.Theme.Name, strings.Join(ThemeNames(), ", "))
		}
	}
	if p.Theme.Icons != "" {
		switch p.Theme.Icons {
		case "nerd", "unicode", "ascii":
		default:
			return fmt.Errorf("invalid %stheme.icons %q (expected nerd, unicode, or ascii)", prefix, p.Theme.Icons)
		}
	}
	colorChecks := []struct {
		slot string
		val  string
	}{
		{"ok", p.Theme.Colors.OK},
		{"warn", p.Theme.Colors.Warn},
		{"critical", p.Theme.Colors.Critical},
		{"model", p.Theme.Colors.Model},
		{"project", p.Theme.Colors.Project},
		{"git", p.Theme.Colors.Git},
		{"muted", p.Theme.Colors.Muted},
		{"accent", p.Theme.Colors.Accent},
		{"separator", p.Theme.Colors.Separator},
		{"number", p.Theme.Colors.Number},
	}
	for _, cc := range colorChecks {
		if cc.val != "" {
			if err := ValidateColor(cc.val); err != nil {
				return fmt.Errorf("%stheme.colors.%s: %w", prefix, cc.slot, err)
			}
		}
	}

	// Thresholds
	if err := validateThresholdPair(p.Thresholds.Context, prefix+"thresholds.context"); err != nil {
		return err
	}
	if err := validateThresholdPair(p.Thresholds.Quota, prefix+"thresholds.quota"); err != nil {
		return err
	}
	if err := validateThresholdPair(p.Thresholds.Memory, prefix+"thresholds.memory"); err != nil {
		return err
	}

	// Context
	if p.Context.BudgetMode != "" {
		switch p.Context.BudgetMode {
		case "autoCompact", "physical":
		default:
			return fmt.Errorf("invalid %scontext.budgetMode %q (expected autoCompact or physical)", prefix, p.Context.BudgetMode)
		}
	}

	// Cost
	if p.Cost.Currency != "" {
		switch p.Cost.Currency {
		case "$", "¥", "both":
		default:
			return fmt.Errorf("invalid %scost.currency %q (expected $, ¥, or both)", prefix, p.Cost.Currency)
		}
	}
	if math.IsNaN(p.Cost.FXRateCNY) || math.IsInf(p.Cost.FXRateCNY, 0) || p.Cost.FXRateCNY < 0 {
		return fmt.Errorf("%scost.fxRateCNY must be > 0", prefix)
	}
	if p.Cost.Source != "" {
		switch p.Cost.Source {
		case "auto", "catalog", "host":
		default:
			return fmt.Errorf("invalid %scost.source %q (expected auto, catalog, or host)", prefix, p.Cost.Source)
		}
	}

	// Behavior
	if p.Behavior.ActivityRetentionSec != nil {
		v := *p.Behavior.ActivityRetentionSec
		if v < 0 || v > 60 {
			return fmt.Errorf("%sbehavior.activityRetentionSec must be integer 0..60", prefix)
		}
	}

	// Pricing
	if p.Pricing.RefreshHours != nil {
		h := *p.Pricing.RefreshHours
		if h < 1 || h > 168 {
			return fmt.Errorf("%spricing.refreshHours must be integer 1..168", prefix)
		}
	}
	if len(p.Pricing.Overrides) > 0 {
		models := make([]string, 0, len(p.Pricing.Overrides))
		for m := range p.Pricing.Overrides {
			models = append(models, m)
		}
		sort.Strings(models)
		for _, m := range models {
			if strings.TrimSpace(m) == "" {
				return fmt.Errorf("%spricing.overrides model key cannot be empty", prefix)
			}
			ov := p.Pricing.Overrides[m]
			priceChecks := []struct {
				name string
				val  *float64
			}{
				{"input", ov.Input},
				{"output", ov.Output},
				{"cacheRead", ov.CacheRead},
				{"cacheWrite5m", ov.CacheWrite5m},
				{"cacheWrite1h", ov.CacheWrite1h},
			}
			for _, pc := range priceChecks {
				if pc.val != nil {
					v := *pc.val
					if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 || v > 10000 {
						return fmt.Errorf("%spricing.overrides.%s.%s must be finite number 0..10000", prefix, m, pc.name)
					}
				}
			}
			if ov.ContextWindow != nil {
				w := *ov.ContextWindow
				if w < 1024 || w > 100_000_000 {
					return fmt.Errorf("%spricing.overrides.%s.contextWindow must be integer 1024..100000000", prefix, m)
				}
			}
		}
	}
	if len(p.Pricing.ChannelMultipliers) > 0 {
		chans := make([]string, 0, len(p.Pricing.ChannelMultipliers))
		for c := range p.Pricing.ChannelMultipliers {
			chans = append(chans, c)
		}
		sort.Strings(chans)
		for _, c := range chans {
			if strings.TrimSpace(c) == "" {
				return fmt.Errorf("%spricing.channelMultipliers key cannot be empty", prefix)
			}
			v := p.Pricing.ChannelMultipliers[c]
			if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 || v > 100 {
				return fmt.Errorf("%spricing.channelMultipliers.%s must be finite number 0..100", prefix, c)
			}
		}
	}

	// Quota
	if p.Quota.AgySyncCooldownSec != nil {
		c := *p.Quota.AgySyncCooldownSec
		if c < 60 || c > 120 {
			return fmt.Errorf("%squota.agySyncCooldownSec must be integer 60..120", prefix)
		}
	}

	// Update (top-level only; forbidden inside hostOverrides)
	if inHostOverride && (p.Update.Mode != "" || p.Update.CheckIntervalHours != nil) {
		return fmt.Errorf("%supdate is not allowed inside hostOverrides", prefix)
	}
	if p.Update.Mode != "" {
		switch p.Update.Mode {
		case "auto", "notify", "off":
		default:
			return fmt.Errorf("invalid %supdate.mode %q (expected auto, notify, or off)", prefix, p.Update.Mode)
		}
	}
	if p.Update.CheckIntervalHours != nil {
		h := *p.Update.CheckIntervalHours
		if h < 1 || h > 168 {
			return fmt.Errorf("%supdate.checkIntervalHours must be integer 1..168", prefix)
		}
	}

	// CustomSegments
	if len(p.CustomSegments) > 0 {
		if targetProject {
			return fmt.Errorf("security policy: cannot define %scustomSegments in workspace project config (--project)", prefix)
		}
		keys := make([]string, 0, len(p.CustomSegments))
		for k := range p.CustomSegments {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			if strings.TrimSpace(k) == "" {
				return fmt.Errorf("%scustomSegments name cannot be empty", prefix)
			}
			seg := p.CustomSegments[k]
			if seg.TimeoutMs != 0 && (seg.TimeoutMs < 50 || seg.TimeoutMs > 5000) {
				return fmt.Errorf("%scustomSegments.%s.timeoutMs must be 50..5000", prefix, k)
			}
			if seg.CacheTTLMs < 0 || seg.CacheTTLMs > 300000 {
				return fmt.Errorf("%scustomSegments.%s.cacheTTLMs must be 0..300000", prefix, k)
			}
		}
	}

	// HostOverrides
	if len(p.HostOverrides) > 0 {
		if inHostOverride {
			return fmt.Errorf("nested hostOverrides is not allowed at %shostOverrides", prefix)
		}
		hosts := make([]string, 0, len(p.HostOverrides))
		for h := range p.HostOverrides {
			hosts = append(hosts, h)
		}
		sort.Strings(hosts)
		for _, h := range hosts {
			if strings.TrimSpace(h) == "" {
				return fmt.Errorf("hostOverrides host key cannot be empty")
			}
			sub := p.HostOverrides[h]
			if sub == nil {
				continue
			}
			if err := validateProfileRecursive(*sub, targetProject, true, "hostOverrides."+h+"."); err != nil {
				return err
			}
		}
	}

	return nil
}

func validateRows(rows []RowSpec, label string) error {
	for i, r := range rows {
		for _, id := range r.Left {
			if strings.TrimSpace(id) == "" {
				return fmt.Errorf("%s[%d].left contains empty segment ID", label, i)
			}
		}
		for _, id := range r.Right {
			if strings.TrimSpace(id) == "" {
				return fmt.Errorf("%s[%d].right contains empty segment ID", label, i)
			}
		}
	}
	return nil
}

func validateMetricSpecSparse(spec MetricDisplaySpec, prefix string) error {
	if spec.ValueFormat != "" {
		switch spec.ValueFormat {
		case "percent", "fraction", "both", "none":
		default:
			return fmt.Errorf("invalid %s.valueFormat %q (expected percent, fraction, both, or none)", prefix, spec.ValueFormat)
		}
	}
	if spec.BarStyle != "" {
		switch spec.BarStyle {
		case "none", "bar", "blocks", "squares":
		default:
			return fmt.Errorf("invalid %s.barStyle %q (expected none, bar, blocks, or squares)", prefix, spec.BarStyle)
		}
	}
	if spec.BarWidth != 0 && (spec.BarWidth < 1 || spec.BarWidth > 40) {
		return fmt.Errorf("%s.barWidth must be integer 1..40", prefix)
	}
	if spec.NarrowBarWidth != 0 && (spec.NarrowBarWidth < 1 || spec.NarrowBarWidth > 20) {
		return fmt.Errorf("%s.narrowBarWidth must be integer 1..20", prefix)
	}
	return nil
}

func validateThresholdPair(tp ThresholdPair, prefix string) error {
	if math.IsNaN(tp.Warn) || math.IsInf(tp.Warn, 0) || tp.Warn < 0 || tp.Warn > 100 {
		return fmt.Errorf("%s.warn must be number 0..100", prefix)
	}
	if math.IsNaN(tp.Critical) || math.IsInf(tp.Critical, 0) || tp.Critical < 0 || tp.Critical > 100 {
		return fmt.Errorf("%s.critical must be number 0..100", prefix)
	}
	if tp.Warn > 0 && tp.Critical > 0 && tp.Warn > tp.Critical {
		return fmt.Errorf("%s.warn (%.1f) must be <= critical (%.1f)", prefix, tp.Warn, tp.Critical)
	}
	return nil
}

// ValidateColor checks whether s is a valid ANSI 16 color name, 0..255 index, or #RRGGBB hex string.
func ValidateColor(s string) error {
	c := strings.TrimSpace(strings.ToLower(s))
	if c == "" {
		return fmt.Errorf("color cannot be empty")
	}
	if _, ok := validColorNames[c]; ok {
		return nil
	}
	if strings.HasPrefix(c, "#") {
		if len(c) != 7 {
			return fmt.Errorf("invalid hex color %q (expected #RRGGBB)", s)
		}
		if _, err := strconv.ParseUint(c[1:], 16, 32); err != nil {
			return fmt.Errorf("invalid hex color %q", s)
		}
		return nil
	}
	if n, err := strconv.Atoi(c); err == nil && n >= 0 && n <= 255 {
		return nil
	}
	return fmt.Errorf("invalid color %q (expected ANSI 16 name, 0-255, or #RRGGBB)", s)
}

// ValidateAndCoerceSet validates a dot-separated or RFC 6901 config key and raw string value,
// returning its RFC 6901 JSON Pointer and strongly-typed JSON value.
func ValidateAndCoerceSet(dotPath, rawVal string, targetProject bool) (string, any, error) {
	parts, err := ParseConfigPath(dotPath)
	if err != nil {
		return "", nil, err
	}

	// Hard security rule: workspace .agent-hud.jsonc MUST NEVER write customSegments.
	if targetProject && isCustomSegmentPath(parts) {
		return "", nil, fmt.Errorf("security policy: cannot set %q in workspace project config (--project)", dotPath)
	}

	ptr := toJSONPointer(parts)
	val, err := validatePartsAndCoerce(parts, rawVal)
	if err != nil {
		return "", nil, err
	}
	return ptr, val, nil
}

// ValidateUnsetPath validates a dot-separated or RFC 6901 key path for deletion.
func ValidateUnsetPath(dotPath string, targetProject bool) (string, error) {
	parts, err := ParseConfigPath(dotPath)
	if err != nil {
		return "", err
	}
	if targetProject && isCustomSegmentPath(parts) {
		return "", fmt.Errorf("security policy: cannot modify %q in workspace project config (--project)", dotPath)
	}
	if !isKnownPath(parts) {
		return "", fmt.Errorf("unknown config key %q", dotPath)
	}
	return toJSONPointer(parts), nil
}

func isCustomSegmentPath(parts []string) bool {
	for _, p := range parts {
		if p == "customSegments" {
			return true
		}
	}
	return false
}

func toJSONPointer(parts []string) string {
	var b strings.Builder
	for _, p := range parts {
		b.WriteByte('/')
		esc := strings.ReplaceAll(p, "~", "~0")
		esc = strings.ReplaceAll(esc, "/", "~1")
		b.WriteString(esc)
	}
	return b.String()
}

func isKnownPath(parts []string) bool {
	if len(parts) == 0 {
		return false
	}
	if parts[0] == "hostOverrides" {
		if len(parts) == 2 && parts[1] != "" {
			return true
		}
		if len(parts) >= 3 && parts[1] != "" {
			// Disallow self-nesting hostOverrides and update inside hostOverrides.
			if parts[2] == "hostOverrides" || parts[2] == "update" {
				return false
			}
			return isKnownPath(parts[2:])
		}
		return false
	}
	switch parts[0] {
	case "$schema", "preset", "locale", "hudLocale":
		return len(parts) == 1
	case "layout":
		if len(parts) == 2 {
			switch parts[1] {
			case "rows", "horizontalPadding", "paddingLeft", "paddingRight", "paddingTop", "rowGap", "alignMode", "minGap", "path":
				return true
			}
		}
		if len(parts) == 3 && parts[1] == "narrow" &&
			(parts[2] == "breakpoint" || parts[2] == "rows" || parts[2] == "hideSegments") {
			return true
		}
		if len(parts) == 3 && parts[1] == "path" &&
			(parts[2] == "style" || parts[2] == "depth" || parts[2] == "maxLength") {
			return true
		}
		return false
	case "metrics":
		if len(parts) == 3 && parts[1] == "default" {
			return isMetricField(parts[2])
		}
		if len(parts) == 3 && parts[1] == "modules" && parts[2] != "" {
			return true
		}
		if len(parts) == 4 && parts[1] == "modules" && parts[2] != "" {
			return isMetricField(parts[3])
		}
		return false
	case "theme":
		if len(parts) == 2 && (parts[1] == "name" || parts[1] == "icons" || parts[1] == "separator") {
			return true
		}
		if len(parts) == 3 && parts[1] == "colors" {
			return isColorSlot(parts[2])
		}
		return false
	case "thresholds":
		if len(parts) == 3 && (parts[1] == "context" || parts[1] == "quota" || parts[1] == "memory") &&
			(parts[2] == "warn" || parts[2] == "critical") {
			return true
		}
		return false
	case "context":
		return len(parts) == 2 && parts[1] == "budgetMode"
	case "cost":
		if len(parts) == 2 && (parts[1] == "enabled" || parts[1] == "currency" || parts[1] == "fxRateCNY" || parts[1] == "showDaily" || parts[1] == "showWeekly" || parts[1] == "source") {
			return true
		}
		return false
	case "behavior":
		if len(parts) == 2 && (parts[1] == "activityRetentionSec" || parts[1] == "offline" || parts[1] == "agyLocalDb") {
			return true
		}
		return false
	case "pricing":
		if len(parts) == 2 && (parts[1] == "autoRefresh" || parts[1] == "refreshHours") {
			return true
		}
		if len(parts) == 3 && parts[1] == "overrides" && strings.TrimSpace(parts[2]) != "" {
			return true
		}
		if len(parts) == 4 && parts[1] == "overrides" && strings.TrimSpace(parts[2]) != "" && isPricingOverrideField(parts[3]) {
			return true
		}
		if len(parts) == 3 && parts[1] == "channelMultipliers" && strings.TrimSpace(parts[2]) != "" {
			return true
		}
		return false
	case "quota":
		if len(parts) == 2 && (parts[1] == "agyAutoSync" || parts[1] == "agySyncCooldownSec") {
			return true
		}
		return false
	case "update":
		if len(parts) == 2 && (parts[1] == "mode" || parts[1] == "checkIntervalHours") {
			return true
		}
		return false
	case "customSegments":
		if len(parts) == 2 && parts[1] != "" {
			return true
		}
		if len(parts) == 3 && parts[1] != "" &&
			(parts[2] == "command" || parts[2] == "timeoutMs" || parts[2] == "cacheTTLMs" || parts[2] == "label") {
			return true
		}
		return false
	default:
		return false
	}
}

func validatePartsAndCoerce(parts []string, raw string) (any, error) {
	if parts[0] == "hostOverrides" && len(parts) >= 3 {
		if parts[2] == "hostOverrides" {
			return nil, fmt.Errorf("nested hostOverrides is not allowed: %q", strings.Join(parts, "."))
		}
		if parts[2] == "update" {
			return nil, fmt.Errorf("update configuration is not allowed inside hostOverrides: %q", strings.Join(parts, "."))
		}
		return validatePartsAndCoerce(parts[2:], raw)
	}
	switch parts[0] {
	case "$schema":
		if len(parts) != 1 {
			return nil, fmt.Errorf("unknown config key %q", strings.Join(parts, "."))
		}
		return raw, nil

	case "preset":
		if len(parts) != 1 {
			return nil, fmt.Errorf("unknown config key %q", strings.Join(parts, "."))
		}
		switch raw {
		case "full", "compact", "minimal", "zen":
			return raw, nil
		default:
			return nil, fmt.Errorf("invalid preset %q (expected full, compact, minimal, or zen)", raw)
		}

	case "locale", "hudLocale":
		if len(parts) != 1 {
			return nil, fmt.Errorf("unknown config key %q", strings.Join(parts, "."))
		}
		if strings.TrimSpace(raw) == "" {
			return nil, fmt.Errorf("%s cannot be empty", parts[0])
		}
		return raw, nil

	case "layout":
		if len(parts) == 2 {
			switch parts[1] {
			case "horizontalPadding":
				n, err := strconv.Atoi(raw)
				if err != nil || n < 0 || n > 20 {
					return nil, fmt.Errorf("layout.horizontalPadding must be integer 0..20")
				}
				return n, nil
			case "paddingLeft":
				n, err := strconv.Atoi(raw)
				if err != nil || n < 0 || n > 20 {
					return nil, fmt.Errorf("layout.paddingLeft must be integer 0..20")
				}
				return n, nil
			case "paddingRight":
				n, err := strconv.Atoi(raw)
				if err != nil || n < 0 || n > 20 {
					return nil, fmt.Errorf("layout.paddingRight must be integer 0..20")
				}
				return n, nil
			case "paddingTop":
				n, err := strconv.Atoi(raw)
				if err != nil || n < 0 || n > 4 {
					return nil, fmt.Errorf("layout.paddingTop must be integer 0..4")
				}
				return n, nil
			case "rowGap":
				n, err := strconv.Atoi(raw)
				if err != nil || n < 0 || n > 2 {
					return nil, fmt.Errorf("layout.rowGap must be integer 0..2")
				}
				return n, nil
			case "alignMode":
				switch raw {
				case "between", "flow":
					return raw, nil
				default:
					return nil, fmt.Errorf("invalid layout.alignMode %q (expected between or flow)", raw)
				}
			case "minGap":
				n, err := strconv.Atoi(raw)
				if err != nil || n < 1 || n > 16 {
					return nil, fmt.Errorf("layout.minGap must be integer 1..16")
				}
				return n, nil
			case "rows":
				var rows []RowSpec
				if err := json.Unmarshal([]byte(raw), &rows); err != nil {
					return nil, fmt.Errorf("layout.rows must be valid JSON array of row specs: %w", err)
				}
				return rows, nil
			}
		}
		if len(parts) == 3 && parts[1] == "path" {
			switch parts[2] {
			case "style":
				switch raw {
				case "basename", "tail", "fish", "full":
					return raw, nil
				default:
					return nil, fmt.Errorf("invalid layout.path.style %q (expected basename, tail, fish, or full)", raw)
				}
			case "depth":
				n, err := strconv.Atoi(raw)
				if err != nil || n < 1 || n > 10 {
					return nil, fmt.Errorf("layout.path.depth must be integer 1..10")
				}
				return n, nil
			case "maxLength":
				n, err := strconv.Atoi(raw)
				if err != nil || n < 8 || n > 120 {
					return nil, fmt.Errorf("layout.path.maxLength must be integer 8..120")
				}
				return n, nil
			}
		}
		if len(parts) == 3 && parts[1] == "narrow" {
			switch parts[2] {
			case "breakpoint":
				n, err := strconv.Atoi(raw)
				if err != nil || n < 40 || n > 300 {
					return nil, fmt.Errorf("layout.narrow.breakpoint must be integer 40..300")
				}
				return n, nil
			case "rows":
				var rows []RowSpec
				if err := json.Unmarshal([]byte(raw), &rows); err != nil {
					return nil, fmt.Errorf("layout.narrow.rows must be valid JSON array: %w", err)
				}
				return rows, nil
			case "hideSegments":
				var list []string
				if strings.HasPrefix(strings.TrimSpace(raw), "[") {
					if err := json.Unmarshal([]byte(raw), &list); err != nil {
						return nil, fmt.Errorf("invalid JSON array for hideSegments: %w", err)
					}
					return list, nil
				}
				if strings.TrimSpace(raw) == "" {
					return []string{}, nil
				}
				for _, item := range strings.Split(raw, ",") {
					if s := strings.TrimSpace(item); s != "" {
						list = append(list, s)
					}
				}
				return list, nil
			}
		}

	case "metrics":
		var field string
		if len(parts) == 3 && parts[1] == "default" {
			field = parts[2]
		} else if len(parts) == 4 && parts[1] == "modules" && parts[2] != "" {
			field = parts[3]
		}
		if field != "" {
			return validateMetricField(field, raw)
		}

	case "theme":
		if len(parts) == 2 && parts[1] == "name" {
			if _, ok := ThemePreset(raw); !ok {
				return nil, fmt.Errorf("invalid theme.name %q (expected %s)", raw, strings.Join(ThemeNames(), ", "))
			}
			return raw, nil
		}
		if len(parts) == 2 && parts[1] == "icons" {
			switch raw {
			case "nerd", "unicode", "ascii":
				return raw, nil
			default:
				return nil, fmt.Errorf("invalid theme.icons %q (expected nerd, unicode, or ascii)", raw)
			}
		}
		if len(parts) == 2 && parts[1] == "separator" {
			return raw, nil
		}
		if len(parts) == 3 && parts[1] == "colors" && isColorSlot(parts[2]) {
			if err := ValidateColor(raw); err != nil {
				return nil, err
			}
			return raw, nil
		}

	case "thresholds":
		if len(parts) == 3 && (parts[1] == "context" || parts[1] == "quota" || parts[1] == "memory") &&
			(parts[2] == "warn" || parts[2] == "critical") {
			f, err := strconv.ParseFloat(raw, 64)
			if err != nil || f < 0 || f > 100 {
				return nil, fmt.Errorf("threshold %q must be number 0..100", strings.Join(parts, "."))
			}
			return f, nil
		}

	case "context":
		if len(parts) == 2 && parts[1] == "budgetMode" {
			switch raw {
			case "autoCompact", "physical":
				return raw, nil
			default:
				return nil, fmt.Errorf("invalid context.budgetMode %q (expected autoCompact or physical)", raw)
			}
		}

	case "cost":
		if len(parts) == 2 {
			switch parts[1] {
			case "currency":
				switch raw {
				case "$", "¥", "both":
					return raw, nil
				default:
					return nil, fmt.Errorf("invalid cost.currency %q (expected $, ¥, or both)", raw)
				}
			case "fxRateCNY":
				f, err := strconv.ParseFloat(raw, 64)
				if err != nil || f <= 0 {
					return nil, fmt.Errorf("cost.fxRateCNY must be > 0")
				}
				return f, nil
			case "enabled", "showDaily", "showWeekly":
				b, err := strconv.ParseBool(raw)
				if err != nil {
					return nil, fmt.Errorf("%s must be true or false", strings.Join(parts, "."))
				}
				return b, nil
			case "source":
				switch raw {
				case "auto", "catalog", "host":
					return raw, nil
				default:
					return nil, fmt.Errorf("invalid cost.source %q (expected auto, catalog, or host)", raw)
				}
			}
		}

	case "behavior":
		if len(parts) == 2 {
			switch parts[1] {
			case "activityRetentionSec":
				n, err := strconv.Atoi(raw)
				if err != nil || n < 0 || n > 60 {
					return nil, fmt.Errorf("behavior.activityRetentionSec must be integer 0..60")
				}
				return n, nil
			case "offline":
				b, err := strconv.ParseBool(raw)
				if err != nil {
					return nil, fmt.Errorf("behavior.offline must be true or false")
				}
				return b, nil
			case "agyLocalDb":
				b, err := strconv.ParseBool(raw)
				if err != nil {
					return nil, fmt.Errorf("behavior.agyLocalDb must be true or false")
				}
				return b, nil
			}
		}

	case "pricing":
		if len(parts) == 2 {
			switch parts[1] {
			case "autoRefresh":
				b, err := strconv.ParseBool(raw)
				if err != nil {
					return nil, fmt.Errorf("pricing.autoRefresh must be true or false")
				}
				return b, nil
			case "refreshHours":
				n, err := strconv.Atoi(raw)
				if err != nil || n < 1 || n > 168 {
					return nil, fmt.Errorf("pricing.refreshHours must be integer 1..168")
				}
				return n, nil
			}
		}
		if len(parts) == 4 && parts[1] == "overrides" && strings.TrimSpace(parts[2]) != "" {
			switch parts[3] {
			case "input", "output", "cacheRead", "cacheWrite5m", "cacheWrite1h":
				f, err := strconv.ParseFloat(raw, 64)
				if err != nil || math.IsNaN(f) || math.IsInf(f, 0) || f < 0 || f > 10000 {
					return nil, fmt.Errorf("%s must be finite number 0..10000", strings.Join(parts, "."))
				}
				return f, nil
			case "contextWindow":
				n, err := strconv.ParseInt(raw, 10, 64)
				if err != nil || n < 1024 || n > 100_000_000 {
					return nil, fmt.Errorf("%s must be integer 1024..100000000", strings.Join(parts, "."))
				}
				return n, nil
			}
		}
		if len(parts) == 3 && parts[1] == "channelMultipliers" && strings.TrimSpace(parts[2]) != "" {
			f, err := strconv.ParseFloat(raw, 64)
			if err != nil || math.IsNaN(f) || math.IsInf(f, 0) || f < 0 || f > 100 {
				return nil, fmt.Errorf("%s must be finite number 0..100", strings.Join(parts, "."))
			}
			return f, nil
		}

	case "quota":
		if len(parts) == 2 {
			switch parts[1] {
			case "agyAutoSync":
				b, err := strconv.ParseBool(raw)
				if err != nil {
					return nil, fmt.Errorf("quota.agyAutoSync must be true or false")
				}
				return b, nil
			case "agySyncCooldownSec":
				n, err := strconv.Atoi(raw)
				if err != nil || n < 60 || n > 120 {
					return nil, fmt.Errorf("quota.agySyncCooldownSec must be integer 60..120")
				}
				return n, nil
			}
		}

	case "update":
		if len(parts) == 2 {
			switch parts[1] {
			case "mode":
				switch raw {
				case "auto", "notify", "off":
					return raw, nil
				default:
					return nil, fmt.Errorf("invalid update.mode %q (expected auto, notify, or off)", raw)
				}
			case "checkIntervalHours":
				n, err := strconv.Atoi(raw)
				if err != nil || n < 1 || n > 168 {
					return nil, fmt.Errorf("update.checkIntervalHours must be integer 1..168")
				}
				return n, nil
			}
		}

	case "customSegments":
		if len(parts) == 3 && parts[1] != "" {
			switch parts[2] {
			case "command", "label":
				return raw, nil
			case "timeoutMs":
				n, err := strconv.Atoi(raw)
				if err != nil || n < 50 || n > 5000 {
					return nil, fmt.Errorf("customSegments timeoutMs must be 50..5000")
				}
				return n, nil
			case "cacheTTLMs":
				n, err := strconv.Atoi(raw)
				if err != nil || n < 0 || n > 300000 {
					return nil, fmt.Errorf("customSegments cacheTTLMs must be 0..300000")
				}
				return n, nil
			}
		}
	}
	return nil, fmt.Errorf("unknown config key %q", strings.Join(parts, "."))
}

func isMetricField(f string) bool {
	switch f {
	case "valueFormat", "barStyle", "barWidth", "narrowBarWidth", "barFilled", "barEmpty":
		return true
	default:
		return false
	}
}

func validateMetricField(field, raw string) (any, error) {
	switch field {
	case "valueFormat":
		switch raw {
		case "percent", "fraction", "both", "none":
			return raw, nil
		default:
			return nil, fmt.Errorf("invalid valueFormat %q (expected percent, fraction, both, or none)", raw)
		}
	case "barStyle":
		switch raw {
		case "none", "bar", "blocks", "squares":
			return raw, nil
		default:
			return nil, fmt.Errorf("invalid barStyle %q (expected none, bar, blocks, or squares)", raw)
		}
	case "barWidth":
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > 40 {
			return nil, fmt.Errorf("barWidth must be integer 1..40")
		}
		return n, nil
	case "narrowBarWidth":
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > 20 {
			return nil, fmt.Errorf("narrowBarWidth must be integer 1..20")
		}
		return n, nil
	case "barFilled", "barEmpty":
		if raw == "" {
			return nil, fmt.Errorf("%s cannot be empty", field)
		}
		return raw, nil
	default:
		return nil, fmt.Errorf("unknown metric field %q", field)
	}
}

func isColorSlot(slot string) bool {
	switch slot {
	case "ok", "warn", "critical", "model", "project", "git", "muted", "accent", "separator", "number":
		return true
	default:
		return false
	}
}
