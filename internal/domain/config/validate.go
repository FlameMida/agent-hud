package config

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

var validColorNames = map[string]struct{}{
	"default": {}, "black": {}, "red": {}, "green": {}, "yellow": {}, "blue": {},
	"magenta": {}, "cyan": {}, "white": {}, "gray": {}, "grey": {},
	"bright_black": {}, "bright_red": {}, "bright_green": {}, "bright_yellow": {},
	"bright_blue": {}, "bright_magenta": {}, "bright_cyan": {}, "bright_white": {},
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

// ValidateAndCoerceSet validates a dot-separated config key and raw string value,
// returning its RFC 6901 JSON Pointer and strongly-typed JSON value.
func ValidateAndCoerceSet(dotPath, rawVal string, targetProject bool) (string, any, error) {
	path := strings.TrimSpace(dotPath)
	if path == "" {
		return "", nil, fmt.Errorf("config key path cannot be empty")
	}
	parts := strings.Split(path, ".")
	for _, p := range parts {
		if p == "" {
			return "", nil, fmt.Errorf("invalid config path %q", dotPath)
		}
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

// ValidateUnsetPath validates a dot-separated key path for deletion.
func ValidateUnsetPath(dotPath string, targetProject bool) (string, error) {
	path := strings.TrimSpace(dotPath)
	if path == "" {
		return "", fmt.Errorf("config key path cannot be empty")
	}
	parts := strings.Split(path, ".")
	for _, p := range parts {
		if p == "" {
			return "", fmt.Errorf("invalid config path %q", dotPath)
		}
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
	if parts[0] == "hostOverrides" && len(parts) >= 3 {
		// Disallow self-nesting hostOverrides inside hostOverrides.
		if parts[2] == "hostOverrides" {
			return false
		}
		return isKnownPath(parts[2:])
	}
	switch parts[0] {
	case "preset", "locale", "hudLocale":
		return len(parts) == 1
	case "layout":
		if len(parts) == 2 && (parts[1] == "rows" || parts[1] == "horizontalPadding") {
			return true
		}
		if len(parts) == 3 && parts[1] == "narrow" &&
			(parts[2] == "breakpoint" || parts[2] == "rows" || parts[2] == "hideSegments") {
			return true
		}
		return false
	case "metrics":
		if len(parts) == 3 && parts[1] == "default" {
			return isMetricField(parts[2])
		}
		if len(parts) == 4 && parts[1] == "modules" && parts[2] != "" {
			return isMetricField(parts[3])
		}
		return false
	case "theme":
		if len(parts) == 2 && (parts[1] == "icons" || parts[1] == "separator") {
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
	case "cost":
		if len(parts) == 2 && (parts[1] == "currency" || parts[1] == "fxRateCNY" || parts[1] == "showDaily" || parts[1] == "showWeekly") {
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
		return validatePartsAndCoerce(parts[2:], raw)
	}
	switch parts[0] {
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
		if len(parts) == 2 && parts[1] == "horizontalPadding" {
			n, err := strconv.Atoi(raw)
			if err != nil || n < 0 || n > 20 {
				return nil, fmt.Errorf("layout.horizontalPadding must be integer 0..20")
			}
			return n, nil
		}
		if len(parts) == 2 && parts[1] == "rows" {
			var rows []RowSpec
			if err := json.Unmarshal([]byte(raw), &rows); err != nil {
				return nil, fmt.Errorf("layout.rows must be valid JSON array of row specs: %w", err)
			}
			return rows, nil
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
			case "showDaily", "showWeekly":
				b, err := strconv.ParseBool(raw)
				if err != nil {
					return nil, fmt.Errorf("%s must be true or false", strings.Join(parts, "."))
				}
				return b, nil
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
		case "none", "bar", "blocks":
			return raw, nil
		default:
			return nil, fmt.Errorf("invalid barStyle %q (expected none, bar, or blocks)", raw)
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
