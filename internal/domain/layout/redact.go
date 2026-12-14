package layout

import (
	"regexp"
	"strings"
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
