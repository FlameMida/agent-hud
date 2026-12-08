package ansi

import (
	"strings"

	"github.com/FlameMida/agent-hud/internal/domain/layout"
)

// SanitizeText removes 7-bit/8-bit terminal escape sequences (CSI, OSC, DCS, SOS, PM, APC),
// C0/C1 control characters, and Unicode BiDi override/isolate control characters.
func SanitizeText(s string) string {
	return layout.SanitizeText(s)
}

// SanitizeURL validates a hyperlink URL for OSC-8 emission, allowing only file: and https:.
func SanitizeURL(raw string) string {
	cleaned := SanitizeText(strings.TrimSpace(raw))
	if cleaned == "" {
		return ""
	}
	low := strings.ToLower(cleaned)
	if !strings.HasPrefix(low, "file:") && !strings.HasPrefix(low, "https:") {
		return ""
	}
	return cleaned
}
