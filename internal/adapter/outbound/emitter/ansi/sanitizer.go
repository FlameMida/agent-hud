package ansi

import (
	"net/url"
	"strings"
	"unicode/utf8"

	"github.com/FlameMida/agent-hud/internal/domain/layout"
)

// SanitizeText removes 7-bit/8-bit terminal escape sequences (CSI, OSC, DCS, SOS, PM, APC),
// C0/C1 control characters, and Unicode BiDi override/isolate control characters.
func SanitizeText(s string) string {
	return layout.SanitizeText(s)
}

// SanitizeURL validates and percent-encodes a hyperlink target for OSC-8 emission.
// Supports https:// URLs and cross-platform local file targets:
//   - POSIX absolute: /tmp/a  b/#x?y/100%done -> file:///tmp/a%20%20b/%23x%3Fy/100%25done
//   - Windows drive absolute: D:\work\apps\MDM -> file:///D:/work/apps/MDM
//   - UNC share: \\server\share\apps\MDM -> file://server/share/apps/MDM
//
// Rejects control characters, Windows drive-relative paths (D:rel\repo), relative paths,
// and non-file/https schemes by returning "".
func SanitizeURL(raw string) string {
	if raw == "" || containsControlOrBiDi(raw) {
		return ""
	}
	low := strings.ToLower(raw)

	// 1. HTTPS URLs.
	if strings.HasPrefix(low, "https://") {
		u, err := url.Parse(raw)
		if err != nil || !strings.EqualFold(u.Scheme, "https") || u.Host == "" {
			return ""
		}
		return u.String()
	}

	// 2. file: scheme (treat payload as raw local/UNC path to safely encode %, #, ?, spaces).
	if strings.HasPrefix(low, "file:") {
		rest := raw[len("file:"):]
		return encodeFileSchemeRest(rest)
	}

	// 3. Direct raw filesystem path (POSIX / Windows drive / UNC).
	return encodeRawFilePath(raw)
}

func encodeFileSchemeRest(rest string) string {
	if !strings.HasPrefix(rest, "//") {
		return ""
	}
	afterSlashes := rest[2:]
	if afterSlashes == "" {
		return ""
	}
	// file:///... -> local POSIX or Windows drive path.
	if strings.HasPrefix(afterSlashes, "/") {
		localPath := afterSlashes[1:]
		// Windows drive: file:///D:/... or file:///D:\...
		if len(localPath) >= 3 && isASCIIAlpha(localPath[0]) && localPath[1] == ':' && (localPath[2] == '/' || localPath[2] == '\\') {
			return encodeWindowsDrivePath(localPath)
		}
		// Reject drive-relative like file:///D:rel/repo.
		if len(localPath) >= 2 && isASCIIAlpha(localPath[0]) && localPath[1] == ':' {
			return ""
		}
		// POSIX absolute: afterSlashes begins with "/".
		return encodePOSIXPath(afterSlashes)
	}
	// Handle file://\\server\share... or file://D:\...
	if strings.HasPrefix(afterSlashes, `\\`) {
		return encodeUNCPath(afterSlashes)
	}
	if len(afterSlashes) >= 2 && isASCIIAlpha(afterSlashes[0]) && afterSlashes[1] == ':' {
		if len(afterSlashes) >= 3 && (afterSlashes[2] == '/' || afterSlashes[2] == '\\') {
			return encodeWindowsDrivePath(afterSlashes)
		}
		return ""
	}
	// UNC form: file://server/share/...
	return encodeUNCPath("//" + afterSlashes)
}

func encodeRawFilePath(raw string) string {
	// UNC: \\server\share\... or //server/share/...
	if strings.HasPrefix(raw, `\\`) || (strings.HasPrefix(raw, "//") && !strings.HasPrefix(raw, "///")) {
		return encodeUNCPath(raw)
	}
	// Windows drive absolute: D:\... or D:/...
	if len(raw) >= 3 && isASCIIAlpha(raw[0]) && raw[1] == ':' && (raw[2] == '\\' || raw[2] == '/') {
		return encodeWindowsDrivePath(raw)
	}
	// Reject Windows drive-relative (D:rel\repo) and bare drive (D:).
	if len(raw) >= 2 && isASCIIAlpha(raw[0]) && raw[1] == ':' {
		return ""
	}
	// POSIX absolute: /...
	if strings.HasPrefix(raw, "/") {
		return encodePOSIXPath(raw)
	}
	return ""
}

func encodePOSIXPath(p string) string {
	parts := strings.Split(p, "/")
	var b strings.Builder
	b.WriteString("file://")
	for i, seg := range parts {
		if i > 0 {
			b.WriteByte('/')
		}
		if seg != "" {
			b.WriteString(url.PathEscape(seg))
		}
	}
	return b.String()
}

func encodeWindowsDrivePath(p string) string {
	drive := p[:2]
	rest := strings.ReplaceAll(p[2:], `\`, "/")
	parts := strings.Split(rest, "/")
	var b strings.Builder
	b.WriteString("file:///")
	b.WriteString(drive)
	for i, seg := range parts {
		if i == 0 && seg == "" {
			continue
		}
		b.WriteByte('/')
		if seg != "" {
			b.WriteString(url.PathEscape(seg))
		}
	}
	if strings.HasSuffix(b.String(), drive) {
		b.WriteByte('/')
	}
	return b.String()
}

func encodeUNCPath(p string) string {
	norm := strings.ReplaceAll(p, `\`, "/")
	trimmed := strings.TrimPrefix(norm, "//")
	parts := strings.Split(trimmed, "/")
	if len(parts) < 2 || parts[0] == "" || parts[1] == "" {
		return ""
	}
	host := parts[0]
	var b strings.Builder
	b.WriteString("file://")
	b.WriteString(url.PathEscape(host))
	for _, seg := range parts[1:] {
		b.WriteByte('/')
		if seg != "" {
			b.WriteString(url.PathEscape(seg))
		}
	}
	return b.String()
}

func containsControlOrBiDi(s string) bool {
	for i := 0; i < len(s); {
		b := s[i]
		if b < 0x20 || b == 0x7f {
			return true
		}
		r, size := utf8.DecodeRuneInString(s[i:])
		if r == utf8.RuneError && size == 1 {
			return true
		}
		if (r >= 0x80 && r <= 0x9f) ||
			(r >= 0x202a && r <= 0x202e) ||
			(r >= 0x2066 && r <= 0x2069) ||
			r == 0x200e || r == 0x200f || r == 0x061c ||
			r == 0x2028 || r == 0x2029 {
			return true
		}
		i += size
	}
	return false
}

func isASCIIAlpha(b byte) bool {
	return (b >= 'A' && b <= 'Z') || (b >= 'a' && b <= 'z')
}
