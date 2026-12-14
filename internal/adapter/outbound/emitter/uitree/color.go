package uitree

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/FlameMida/agent-hud/internal/domain/config"
	"github.com/FlameMida/agent-hud/internal/domain/layout"
)

var validCodexNamedColors = map[string]bool{
	"primary": true, "surface": true, "accent": true,
	"black": true, "red": true, "green": true, "yellow": true,
	"blue": true, "magenta": true, "cyan": true, "white": true,
	"status-model": true, "status-path": true, "status-branch": true,
	"status-state": true, "status-usage": true, "status-limit": true,
	"status-metadata": true, "status-mode": true, "status-thread": true,
	"status-progress": true,
}

var ansi16Hex = [16]string{
	"#000000", "#800000", "#008000", "#808000",
	"#000080", "#800080", "#008080", "#C0C0C0",
	"#808080", "#FF5555", "#55FF55", "#FFFF55",
	"#5555FF", "#FF55FF", "#55FFFF", "#FFFFFF",
}

var brightColorHex = map[string]string{
	"bright_black":   "#808080",
	"gray":           "#808080",
	"grey":           "#808080",
	"bright_red":     "#FF5555",
	"bright_green":   "#55FF55",
	"bright_yellow":  "#FFFF55",
	"bright_blue":    "#5555FF",
	"bright_magenta": "#FF55FF",
	"bright_cyan":    "#55FFFF",
	"bright_white":   "#FFFFFF",
}

// resolveColor maps a LayoutIR ColorRole + ThemeSpec into a valid Codex UiTree Color token.
// Unmodified themes (!ExplicitName && !ExplicitColors.Has(slot)) use Codex native semantic colors;
// any explicit theme.name (including "default") or explicit theme.colors.<slot> (even matching default hex)
// passes through as a valid Codex color or normalized #RRGGBB.
func resolveColor(role layout.ColorRole, theme config.ThemeSpec) string {
	if role == layout.RoleDefault {
		return ""
	}
	if !theme.ExplicitName && !theme.ExplicitColors.Has(string(role)) {
		return semanticCodexColor(role)
	}
	configured := strings.TrimSpace(paletteSlot(role, theme.Colors))
	if configured == "" {
		return semanticCodexColor(role)
	}
	return normalizeExplicitCodexColor(configured)
}

func semanticCodexColor(role layout.ColorRole) string {
	switch role {
	case layout.RoleModel:
		return "status-model"
	case layout.RoleProject:
		return "status-path"
	case layout.RoleGit:
		return "status-branch"
	case layout.RoleMuted, layout.RoleSeparator:
		return "status-metadata"
	case layout.RoleAccent:
		return "accent"
	case layout.RoleOK:
		return "green"
	case layout.RoleWarn:
		return "yellow"
	case layout.RoleCritical:
		return "red"
	case layout.RoleNumber:
		return "primary"
	default:
		return ""
	}
}

func paletteSlot(role layout.ColorRole, p config.ColorPalette) string {
	switch role {
	case layout.RoleOK:
		return p.OK
	case layout.RoleWarn:
		return p.Warn
	case layout.RoleCritical:
		return p.Critical
	case layout.RoleModel:
		return p.Model
	case layout.RoleProject:
		return p.Project
	case layout.RoleGit:
		return p.Git
	case layout.RoleMuted:
		return p.Muted
	case layout.RoleAccent:
		return p.Accent
	case layout.RoleSeparator:
		return p.Separator
	case layout.RoleNumber:
		return p.Number
	default:
		return ""
	}
}

func normalizeExplicitCodexColor(spec string) string {
	raw := strings.TrimSpace(spec)
	if raw == "" || strings.EqualFold(raw, "default") {
		return ""
	}
	low := strings.ToLower(raw)
	if validCodexNamedColors[low] {
		return low
	}
	if len(raw) == 7 && raw[0] == '#' {
		if isHex6(raw[1:]) {
			return strings.ToUpper(raw)
		}
		return ""
	}
	if hx, ok := brightColorHex[low]; ok {
		return hx
	}
	if n, err := strconv.Atoi(low); err == nil && n >= 0 && n <= 255 {
		return xterm256ToHex(n)
	}
	return ""
}

func isHex6(s string) bool {
	if len(s) != 6 {
		return false
	}
	for i := 0; i < 6; i++ {
		c := s[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') && (c < 'A' || c > 'F') {
			return false
		}
	}
	return true
}

func xterm256ToHex(n int) string {
	if n < 0 {
		n = 0
	}
	if n < 16 {
		return ansi16Hex[n]
	}
	if n <= 231 {
		idx := n - 16
		rIdx := idx / 36
		gIdx := (idx % 36) / 6
		bIdx := idx % 6
		cube := [6]int{0, 95, 135, 175, 215, 255}
		return fmt.Sprintf("#%02X%02X%02X", cube[rIdx], cube[gIdx], cube[bIdx])
	}
	v := 8 + 10*(n-232)
	if v > 255 {
		v = 255
	}
	return fmt.Sprintf("#%02X%02X%02X", v, v, v)
}
