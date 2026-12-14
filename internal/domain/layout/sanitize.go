package layout

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// SanitizeText removes 7-bit/8-bit terminal escape sequences (CSI, OSC, DCS, SOS, PM, APC),
// C0/C1 control characters, and Unicode BiDi override/isolate control characters.
// Pure string processing with zero I/O so both ANSI and UiTree emitters share one source of truth.
func SanitizeText(s string) string {
	if s == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(len(s))

	for i := 0; i < len(s); {
		ch := s[i]
		if ch == 0x1b { // ESC
			i = skip7BitEscape(s, i)
			continue
		}
		if ch < 0x20 || ch == 0x7f {
			// Drop C0 control characters and DEL so untrusted strings cannot forge lines or bells.
			i++
			continue
		}

		r, size := utf8.DecodeRuneInString(s[i:])
		if r == utf8.RuneError && size == 1 {
			i++
			continue
		}

		// Handle 8-bit C1 control characters (U+0080..U+009F).
		if r >= 0x80 && r <= 0x9f {
			switch r {
			case 0x9b: // C1 CSI
				i = skipCSIParams(s, i+size)
			case 0x9d: // C1 OSC
				i = skipStringTerminated(s, i+size, true)
			case 0x90, 0x98, 0x9e, 0x9f: // C1 DCS, SOS, PM, APC
				i = skipStringTerminated(s, i+size, false)
			default:
				i += size
			}
			continue
		}

		if isBiDiControl(r) || r == 0x2028 || r == 0x2029 {
			i += size
			continue
		}

		b.WriteRune(r)
		i += size
	}
	return b.String()
}

func skip7BitEscape(s string, start int) int {
	if start+1 >= len(s) {
		return len(s)
	}
	next := s[start+1]
	switch next {
	case '[': // CSI
		return skipCSIParams(s, start+2)
	case ']': // OSC
		return skipStringTerminated(s, start+2, true)
	case 'P', 'X', '^', '_': // DCS, SOS, PM, APC
		return skipStringTerminated(s, start+2, false)
	default:
		i := start + 1
		for i < len(s) && s[i] >= 0x20 && s[i] <= 0x2f {
			i++
		}
		if i < len(s) {
			i++
		}
		return i
	}
}

func skipCSIParams(s string, i int) int {
	for i < len(s) && s[i] >= 0x30 && s[i] <= 0x3f {
		i++
	}
	for i < len(s) && s[i] >= 0x20 && s[i] <= 0x2f {
		i++
	}
	if i < len(s) && s[i] >= 0x40 && s[i] <= 0x7e {
		i++
	}
	return i
}

func skipStringTerminated(s string, i int, allowBEL bool) int {
	for i < len(s) {
		if allowBEL && s[i] == 0x07 {
			return i + 1
		}
		if s[i] == 0x1b && i+1 < len(s) && s[i+1] == '\\' {
			return i + 2
		}
		if s[i] >= 0x80 {
			r, size := utf8.DecodeRuneInString(s[i:])
			if r == 0x9c {
				return i + size
			}
			i += size
			continue
		}
		i++
	}
	return len(s)
}

func isBiDiControl(r rune) bool {
	return (r >= 0x202a && r <= 0x202e) || // LRE, RLE, PDF, LRO, RLO
		(r >= 0x2066 && r <= 0x2069) || // LRI, RLI, FSI, PDI
		r == 0x200e || r == 0x200f || r == 0x061c
}

// SanitizeSeparator sanitizes a separator string and strips any leading zero-width combining,
// variation selector (VS1..VS16 / Supplement), ZWJ/ZWNJ, or emoji skin-tone modifier runes
// that could attach to the preceding segment's final character and inflate visible column width.
func SanitizeSeparator(rawSep string) string {
	s := SanitizeText(rawSep)
	for len(s) > 0 {
		r, size := utf8.DecodeRuneInString(s)
		if !isLeadingAttachableModifier(r) {
			break
		}
		s = s[size:]
	}
	return s
}

func isLeadingAttachableModifier(r rune) bool {
	if (r >= 0xfe00 && r <= 0xfe0f) || (r >= 0xe0100 && r <= 0xe01ef) {
		return true
	}
	if r == 0x200d || r == 0x200c {
		return true
	}
	if r >= 0x1f3fb && r <= 0x1f3ff {
		return true
	}
	return unicode.Is(unicode.Mn, r) || unicode.Is(unicode.Me, r) || unicode.Is(unicode.Cf, r)
}
