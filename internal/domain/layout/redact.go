package layout

import (
	"regexp"
	"strings"
	"unicode/utf8"
)

const redactMaxCols = 48

var (
	reBearerAuth = regexp.MustCompile(`(?i)\b(bearer|basic)\s+[A-Za-z0-9._~+/=-]{4,}`)
	reJWTToken   = regexp.MustCompile(`eyJ[A-Za-z0-9_-]{8,}\.eyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}`)
	reAPIKeys    = regexp.MustCompile(`\b(?:sk-[A-Za-z0-9_-]{6,}|gh[pousr]_[A-Za-z0-9]{8,}|github_pat_[A-Za-z0-9_]{8,}|AIza[0-9A-Za-z_-]{8,}|AKIA[0-9A-Z]{16}|xox[baprs]-[A-Za-z0-9-]{8,}|glpat-[A-Za-z0-9_-]{8,}|npm_[A-Za-z0-9]{8,})\b`)
	reQueryKey   = regexp.MustCompile(`(?i)([?&](?:api[_-]?key|apikey|token|access[_-]?token|secret|password|passwd|auth|key|signature|sig)=)([^&\s'"#]+)`)
	reFlagSecret = regexp.MustCompile(`(?i)((?:--?(?:api[-_]?key|token|secret|password)|\b(?:api_key|auth_token|access_token|secret_key|password))[=\s]+)([^\s'"&#]+)`)
	reEmail      = regexp.MustCompile(`[A-Za-z0-9._%+\-]+@[A-Za-z0-9.\-]+\.[A-Za-z]{2,}`)
	reAgyScope   = regexp.MustCompile(`(?i)agy-[0-9a-f]{12}`)
	reMultiSpace = regexp.MustCompile(`\s+`)
)

// RedactText strips control/escape sequences and masks credentials, tokens, URL query secrets,
// email addresses, and internal agy-<12hex> account scopes WITHOUT truncating visible width.
func RedactText(s string) string {
	if s == "" {
		return ""
	}
	// Replace line/tab breaks with spaces before SanitizeText so tokens don't fuse together.
	s = strings.NewReplacer("\r", " ", "\n", " ", "\t", " ").Replace(s)
	s = SanitizeText(s)
	if s == "" {
		return ""
	}

	s = reBearerAuth.ReplaceAllString(s, "***")
	s = reJWTToken.ReplaceAllString(s, "***")
	s = reAPIKeys.ReplaceAllString(s, "***")
	s = reQueryKey.ReplaceAllString(s, "${1}***")
	s = reFlagSecret.ReplaceAllString(s, "${1}***")
	s = reEmail.ReplaceAllString(s, "***")
	s = reAgyScope.ReplaceAllString(s, "agy-***")
	return strings.TrimSpace(reMultiSpace.ReplaceAllString(s, " "))
}

// RedactSensitive strips control/escape sequences, masks credentials, tokens, URL query secrets,
// and email addresses, and caps visible width to 48 terminal columns.
// Intentionally separate from SanitizeText (which only strips control/escape codes).
func RedactSensitive(s string) string {
	s = RedactText(s)
	if s == "" {
		return ""
	}
	return TruncateVisible(s, redactMaxCols, "…")
}

// RedactPathSensitive strips control/escape sequences and masks sensitive credentials, tokens,
// query secrets, email addresses, and internal agy-<12hex> account identifiers in file paths.
// Unlike RedactSensitive/RedactText, it NEVER caps visible width at 48 columns and NEVER collapses
// or trims legal consecutive or trailing spaces inside directory names.
func RedactPathSensitive(raw string) (display string, sensitive bool) {
	if raw == "" {
		return "", false
	}
	sanitized := SanitizeText(raw)
	if sanitized == "" {
		return "", false
	}
	redacted := sanitized
	redacted = reBearerAuth.ReplaceAllString(redacted, "***")
	redacted = reJWTToken.ReplaceAllString(redacted, "***")
	redacted = reAPIKeys.ReplaceAllString(redacted, "***")
	redacted = reQueryKey.ReplaceAllString(redacted, "${1}***")
	redacted = reFlagSecret.ReplaceAllString(redacted, "${1}***")
	redacted = reEmail.ReplaceAllString(redacted, "***")
	redacted = reAgyScope.ReplaceAllString(redacted, "agy-***")
	return redacted, redacted != sanitized
}

type sgrMarker struct {
	offset int
	seq    string
}

// MaskSecretsPreserveWhitespace strips non-SGR control/escape sequences and masks sensitive
// credentials, tokens, URL query secrets, email addresses, and internal agy-<12hex> scopes
// while preserving leading/trailing whitespace, consecutive spaces, and valid SGR sequences.
func MaskSecretsPreserveWhitespace(s string) string {
	if s == "" {
		return ""
	}
	plain, sgrs := sanitizeKeepSGR(s)
	if plain == "" && len(sgrs) == 0 {
		return ""
	}

	replaceFull := func(re *regexp.Regexp, repl string) {
		plain, sgrs = applyMaskPreserveSGR(plain, sgrs, re, func(m []int) (int, int, string) {
			return m[0], m[1], repl
		})
	}
	replaceGroup2 := func(re *regexp.Regexp, repl string) {
		plain, sgrs = applyMaskPreserveSGR(plain, sgrs, re, func(m []int) (int, int, string) {
			if len(m) >= 6 && m[4] >= 0 && m[5] >= 0 {
				return m[4], m[5], repl
			}
			return m[0], m[1], repl
		})
	}

	replaceFull(reBearerAuth, "***")
	replaceFull(reJWTToken, "***")
	replaceFull(reAPIKeys, "***")
	replaceGroup2(reQueryKey, "***")
	replaceGroup2(reFlagSecret, "***")
	replaceFull(reEmail, "***")
	replaceFull(reAgyScope, "agy-***")

	return reassembleSGR(plain, sgrs)
}

func sanitizeKeepSGR(s string) (string, []sgrMarker) {
	var b strings.Builder
	b.Grow(len(s))
	var sgrs []sgrMarker

	for i := 0; i < len(s); {
		ch := s[i]
		if ch == 0x1b {
			if end, ok := match7BitSGR(s, i); ok {
				sgrs = append(sgrs, sgrMarker{offset: b.Len(), seq: s[i:end]})
				i = end
				continue
			}
			i = skip7BitEscape(s, i)
			continue
		}
		if ch == '\t' || ch == '\r' || ch == '\n' {
			b.WriteByte(' ')
			i++
			continue
		}
		if ch < 0x20 || ch == 0x7f {
			i++
			continue
		}
		r, size := utf8.DecodeRuneInString(s[i:])
		if r == utf8.RuneError && size == 1 {
			i++
			continue
		}
		if r >= 0x80 && r <= 0x9f {
			switch r {
			case 0x9b:
				i = skipCSIParams(s, i+size)
			case 0x9d:
				i = skipStringTerminated(s, i+size, true)
			case 0x90, 0x98, 0x9e, 0x9f:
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
	return b.String(), sgrs
}

func match7BitSGR(s string, start int) (int, bool) {
	if start+2 >= len(s) || s[start] != 0x1b || s[start+1] != '[' {
		return 0, false
	}
	i := start + 2
	for i < len(s) {
		c := s[i]
		if (c >= '0' && c <= '9') || c == ';' || c == ':' {
			i++
			continue
		}
		if c == 'm' {
			return i + 1, true
		}
		return 0, false
	}
	return 0, false
}

func applyMaskPreserveSGR(plain string, sgrs []sgrMarker, re *regexp.Regexp, spanFn func([]int) (int, int, string)) (string, []sgrMarker) {
	matches := re.FindAllStringSubmatchIndex(plain, -1)
	if len(matches) == 0 {
		return plain, sgrs
	}

	var out strings.Builder
	out.Grow(len(plain))
	newSGRs := make([]sgrMarker, 0, len(sgrs))

	plainPos := 0
	sgrIdx := 0
	for _, m := range matches {
		start, end, repl := spanFn(m)
		if start < plainPos || end < start || end > len(plain) {
			continue
		}
		for sgrIdx < len(sgrs) && sgrs[sgrIdx].offset <= start {
			newSGRs = append(newSGRs, sgrMarker{
				offset: out.Len() + (sgrs[sgrIdx].offset - plainPos),
				seq:    sgrs[sgrIdx].seq,
			})
			sgrIdx++
		}
		out.WriteString(plain[plainPos:start])
		out.WriteString(repl)
		// Any SGR sequences strictly inside the masked span are emitted right after the mask
		// so terminal styling state stays balanced without splitting the secret.
		for sgrIdx < len(sgrs) && sgrs[sgrIdx].offset < end {
			newSGRs = append(newSGRs, sgrMarker{
				offset: out.Len(),
				seq:    sgrs[sgrIdx].seq,
			})
			sgrIdx++
		}
		plainPos = end
	}
	for sgrIdx < len(sgrs) {
		newSGRs = append(newSGRs, sgrMarker{
			offset: out.Len() + (sgrs[sgrIdx].offset - plainPos),
			seq:    sgrs[sgrIdx].seq,
		})
		sgrIdx++
	}
	out.WriteString(plain[plainPos:])
	return out.String(), newSGRs
}

func reassembleSGR(plain string, sgrs []sgrMarker) string {
	if len(sgrs) == 0 {
		return plain
	}
	var out strings.Builder
	extra := 0
	for _, m := range sgrs {
		extra += len(m.seq)
	}
	out.Grow(len(plain) + extra)
	pos := 0
	for _, m := range sgrs {
		off := m.offset
		if off < pos {
			off = pos
		}
		if off > len(plain) {
			off = len(plain)
		}
		out.WriteString(plain[pos:off])
		out.WriteString(m.seq)
		pos = off
	}
	out.WriteString(plain[pos:])
	return out.String()
}
