package layout

import (
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"strings"
	"unicode/utf8"
)

const redactMaxCols = 48

var (
	reURLUserInfo = regexp.MustCompile(`(?i)((?:[a-z][a-z0-9+.-]*:)?//)([^/\s?#]+)@`)
	reBearerAuth  = regexp.MustCompile(`(?i)(^|[^A-Za-z0-9])(bearer|basic)\s+[A-Za-z0-9._~+/=-]{4,}`)
	reJWTToken    = regexp.MustCompile(`eyJ[A-Za-z0-9_-]{8,}\.eyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}`)
	reAPIKeys     = regexp.MustCompile(`(^|[^A-Za-z0-9])(?:sk-[A-Za-z0-9_-]{6,}|gh[pousr]_[A-Za-z0-9]{8,}|github_pat_[A-Za-z0-9_]{8,}|AIza[0-9A-Za-z_-]{8,}|AKIA[0-9A-Z]{16}|xox[baprs]-[A-Za-z0-9-]{8,}|glpat-[A-Za-z0-9_-]{8,}|npm_[A-Za-z0-9]{8,})`)
	reQueryKey    = regexp.MustCompile(`(?i)([?&](?:api[_-]?key|apikey|token|access[_-]?token|secret|password|passwd|auth|key|signature|sig)=)([^&\s'"#]+)`)
	reFlagSecret  = regexp.MustCompile(`(?i)((?:^|[^A-Za-z0-9])(?:--?(?:api[-_]?key|token|secret|password)|(?:api_key|auth_token|access_token|secret_key|password))[=\s]+)([^\s'"&#]+)`)
	reEmail       = regexp.MustCompile(`[A-Za-z0-9._%+\-]+@[A-Za-z0-9.\-]+\.[A-Za-z]{2,}`)
	reAgyScope    = regexp.MustCompile(`(?i)agy-[0-9a-f]{12}`)
	reMultiSpace  = regexp.MustCompile(`\s+`)

	reReservedModelFull        = regexp.MustCompile(`^(?i)(?:redacted|ext)-(?:model|provider)(?:-c)?-[0-9a-f]{12}(?:/.*)?$`)
	reURLSchemePrefix          = regexp.MustCompile(`(?i)^[a-z][a-z0-9+.-]*://`)
	reSafeModelVersionAtSuffix = regexp.MustCompile(`(?i)^(?:[0-9]{6,8}|v?[0-9]+(?:\.[0-9]+)*|latest)$`)
	reValidInternalToolCallID  = regexp.MustCompile(`^(?:__hud_anon:[0-9]+|call-[0-9a-f]{12}|ext-[0-9a-f]{12}|pi-call-[0-9]+-[0-9]+)$`)
)

// RedactText strips control/escape sequences and masks credentials, tokens, URL userinfo/query secrets,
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

	s = reURLUserInfo.ReplaceAllString(s, "${1}***@")
	s = reBearerAuth.ReplaceAllString(s, "${1}***")
	s = reJWTToken.ReplaceAllString(s, "***")
	s = reAPIKeys.ReplaceAllString(s, "${1}***")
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
	redacted = reURLUserInfo.ReplaceAllString(redacted, "${1}***@")
	redacted = reBearerAuth.ReplaceAllString(redacted, "${1}***")
	redacted = reJWTToken.ReplaceAllString(redacted, "***")
	redacted = reAPIKeys.ReplaceAllString(redacted, "${1}***")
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
	replaceAfterGroup1 := func(re *regexp.Regexp, repl string) {
		plain, sgrs = applyMaskPreserveSGR(plain, sgrs, re, func(m []int) (int, int, string) {
			if len(m) >= 4 && m[3] >= 0 {
				return m[3], m[1], repl
			}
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

	replaceGroup2(reURLUserInfo, "***")
	replaceAfterGroup1(reBearerAuth, "***")
	replaceFull(reJWTToken, "***")
	replaceAfterGroup1(reAPIKeys, "***")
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

func normalizeModelKind(kind string) string {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "provider":
		return "provider"
	default:
		return "model"
	}
}

func sha256Hex12(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])[:12]
}

func hasReservedModelPrefix(s string) bool {
	low := strings.ToLower(s)
	return strings.HasPrefix(low, "redacted-model-") ||
		strings.HasPrefix(low, "redacted-provider-") ||
		strings.HasPrefix(low, "ext-model-") ||
		strings.HasPrefix(low, "ext-provider-")
}

func isSafeModelTailChar(r rune) bool {
	return (r >= 'A' && r <= 'Z') ||
		(r >= 'a' && r <= 'z') ||
		(r >= '0' && r <= '9') ||
		r == '.' || r == '_' || r == ':' || r == '-' ||
		r == '[' || r == ']' || r == '(' || r == ')' || r == ' '
}

func isSafeModelPrefixSeg(seg string) bool {
	if seg == "" || len(seg) > 32 {
		return false
	}
	if strings.HasPrefix(strings.ToLower(seg), "mcp__") {
		return false
	}
	for i := 0; i < len(seg); i++ {
		c := seg[i]
		if !((c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '_' || c == '-') {
			return false
		}
	}
	return true
}

func isSafeModelTailSeg(seg string) bool {
	if seg == "" || len(seg) > 64 {
		return false
	}
	if strings.HasPrefix(strings.ToLower(seg), "mcp__") {
		return false
	}
	for _, r := range seg {
		if !isSafeModelTailChar(r) {
			return false
		}
	}
	return true
}

func cleanSafeModelLastSeg(seg string) string {
	seg = strings.TrimSpace(seg)
	if seg == "" || strings.Contains(seg, "*") {
		return ""
	}
	if idx := strings.Index(seg, "@"); idx >= 0 {
		before := strings.TrimSpace(seg[:idx])
		after := strings.TrimSpace(seg[idx+1:])
		if before == "" || strings.Contains(before, ":") || !reSafeModelVersionAtSuffix.MatchString(after) {
			return ""
		}
		seg = before
	}
	if isSafeModelTailSeg(seg) {
		return seg
	}
	if idx := strings.Index(seg, ":"); idx >= 0 {
		trimmed := strings.TrimSpace(seg[:idx])
		if isSafeModelTailSeg(trimmed) {
			return trimmed
		}
	}
	return ""
}

func isCleanSafeModelIdent(norm string) bool {
	if norm == "" || hasReservedModelPrefix(norm) {
		return false
	}
	if RedactText(norm) != norm {
		return false
	}
	if strings.Contains(norm, "://") || strings.Contains(norm, "//") ||
		strings.ContainsAny(norm, "?#@=&*") {
		return false
	}
	segs := strings.Split(norm, "/")
	for _, seg := range segs {
		if seg == "" || strings.HasPrefix(strings.ToLower(seg), "mcp__") {
			return false
		}
		for _, r := range seg {
			if !isSafeModelTailChar(r) {
				return false
			}
		}
	}
	return true
}

func stripURLAuthorityFromPath(s string) (pathPart string, hadAuthority bool) {
	if loc := reURLSchemePrefix.FindStringIndex(s); loc != nil {
		rest := s[loc[1]:]
		slash := strings.Index(rest, "/")
		if slash < 0 {
			return "", true
		}
		return rest[slash+1:], true
	}
	if strings.HasPrefix(s, "//") {
		rest := s[2:]
		slash := strings.Index(rest, "/")
		if slash < 0 {
			return "", true
		}
		return rest[slash+1:], true
	}
	return s, false
}

func extractSafeChannelAndTail(norm string) (safeChannel0 string, safeModelSuffix string) {
	masked := RedactText(norm)
	rawWork := norm
	if idx := strings.IndexAny(masked, "?#"); idx >= 0 {
		masked = masked[:idx]
	}
	if idx := strings.IndexAny(rawWork, "?#"); idx >= 0 {
		rawWork = rawWork[:idx]
	}
	maskedPath, hadAuth := stripURLAuthorityFromPath(masked)
	rawPath, rawHadAuth := stripURLAuthorityFromPath(rawWork)
	if rawHadAuth {
		hadAuth = true
	}
	if maskedPath == "" {
		return "", ""
	}
	segs := strings.Split(maskedPath, "/")
	rawSegs := strings.Split(rawPath, "/")

	// Decoupled safeChannel0: only when no URL authority, >=2 segments, segs[0] strictly [A-Za-z0-9_-] <=32,
	// non-mcp__, and unredacted rawSegs[0] == segs[0].
	if !hadAuth && len(segs) >= 2 && len(rawSegs) >= 1 &&
		!hasReservedModelPrefix(segs[0]) &&
		isSafeModelPrefixSeg(segs[0]) &&
		rawSegs[0] == segs[0] {
		safeChannel0 = segs[0]
	}

	// Find last segment containing "***", reserved prefix, or unsafe characters.
	lastUnsafe := -1
	for i, seg := range segs {
		if seg == "" || strings.Contains(seg, "***") || strings.Contains(seg, "*") ||
			strings.ContainsAny(seg, "?#=&") || hasReservedModelPrefix(seg) {
			lastUnsafe = i
			continue
		}
		if i < len(segs)-1 {
			if !isSafeModelPrefixSeg(seg) {
				lastUnsafe = i
			}
		} else {
			if cleanSafeModelLastSeg(seg) == "" {
				lastUnsafe = i
			}
		}
	}
	if lastUnsafe == len(segs)-1 {
		return safeChannel0, ""
	}

	tailSegs := segs[lastUnsafe+1:]
	if len(tailSegs) > 3 {
		tailSegs = tailSegs[len(tailSegs)-3:]
	}
	cleaned := make([]string, 0, len(tailSegs))
	for i, seg := range tailSegs {
		if i == len(tailSegs)-1 {
			c := cleanSafeModelLastSeg(seg)
			if c == "" {
				return safeChannel0, ""
			}
			cleaned = append(cleaned, c)
		} else {
			if !isSafeModelPrefixSeg(seg) {
				return safeChannel0, ""
			}
			cleaned = append(cleaned, seg)
		}
	}
	if len(cleaned) == 0 {
		return safeChannel0, ""
	}
	return safeChannel0, strings.Join(cleaned, "/")
}

// SanitizeExternalModelIdentifier sanitizes untrusted external model/provider identifiers using a
// positive allowlist, URL authority stripping, decoupled safeChannel0 (-c-) preservation, and
// collision-proof ext-<kind>-* escaping for inputs colliding with internal reserved prefixes.
func SanitizeExternalModelIdentifier(raw, kind string) string {
	k := normalizeModelKind(kind)
	norm := strings.TrimSpace(SanitizeText(strings.NewReplacer("\r", " ", "\n", " ", "\t", " ").Replace(raw)))
	if norm == "" {
		return ""
	}

	if hasReservedModelPrefix(norm) {
		h12 := sha256Hex12("ext:" + k + ":" + norm)
		if k == "model" {
			_, tail := extractSafeChannelAndTail(norm)
			if tail != "" {
				return "ext-" + k + "-" + h12 + "/" + tail
			}
		}
		return "ext-" + k + "-" + h12
	}

	if isCleanSafeModelIdent(norm) {
		return norm
	}

	h12 := sha256Hex12(k + ":" + norm)
	if k != "model" {
		return "redacted-" + k + "-" + h12
	}

	safeCh0, safeTail := extractSafeChannelAndTail(norm)
	if safeTail != "" {
		if safeCh0 != "" {
			combined := safeTail
			if !strings.EqualFold(safeTail, safeCh0) && !strings.HasPrefix(strings.ToLower(safeTail), strings.ToLower(safeCh0)+"/") {
				combined = safeCh0 + "/" + safeTail
			}
			return "redacted-model-c-" + h12 + "/" + combined
		}
		return "redacted-model-" + h12 + "/" + safeTail
	}
	return "redacted-model-" + h12
}

// EnsureInternalModelSanitized validates already-versioned internal model/provider identifiers
// idempotently without double-escaping valid reserved prefixes, falling back to external
// sanitization if any secret or malformed character is detected.
func EnsureInternalModelSanitized(raw, kind string) string {
	k := normalizeModelKind(kind)
	norm := strings.TrimSpace(SanitizeText(strings.NewReplacer("\r", " ", "\n", " ", "\t", " ").Replace(raw)))
	if norm == "" {
		return ""
	}
	if hasReservedModelPrefix(norm) {
		if reReservedModelFull.MatchString(norm) && RedactText(norm) == norm &&
			!strings.Contains(norm, "://") && !strings.Contains(norm, "//") &&
			!strings.ContainsAny(norm, "?#@=&*") {
			segs := strings.Split(norm, "/")
			valid := true
			for i := 1; i < len(segs); i++ {
				if segs[i] == "" || strings.HasPrefix(strings.ToLower(segs[i]), "mcp__") {
					valid = false
					break
				}
				for _, r := range segs[i] {
					if !isSafeModelTailChar(r) {
						valid = false
						break
					}
				}
			}
			if valid {
				return norm
			}
		}
		return SanitizeExternalModelIdentifier(norm, k)
	}
	if isCleanSafeModelIdent(norm) {
		return norm
	}
	return SanitizeExternalModelIdentifier(norm, k)
}

// EncodeCorrelationID deterministically hashes any non-empty external correlation ID into an opaque
// cid-<16hex> token without shape-based skipping, preventing collision between x and EncodeCorrelationID(x).
func EncodeCorrelationID(rawID string) string {
	norm := strings.TrimSpace(rawID)
	if norm == "" {
		return ""
	}
	sum := sha256.Sum256([]byte("cid:" + norm))
	return "cid-" + hex.EncodeToString(sum[:8])
}

// RedactMCPServerName redacts sensitive credentials/tokens/emails/scopes from an MCP server name
// BEFORE any display truncation and caps stored output to 64 UTF-8 bytes on rune boundaries.
func RedactMCPServerName(raw string) string {
	s := RedactText(raw)
	if s == "" {
		return ""
	}
	if len(s) <= 64 {
		return s
	}
	var b strings.Builder
	b.Grow(64)
	for _, r := range s {
		rl := utf8.RuneLen(r)
		if rl < 0 {
			continue
		}
		if b.Len()+rl > 64 {
			break
		}
		b.WriteRune(r)
	}
	return strings.TrimSpace(b.String())
}

// AnonToolCorrKey derives a deterministic cleartext-free k-<12hex> correlation key from a raw tool name
// so anonymous start/end calls pair losslessly even when two sensitive tools share the same redacted label.
func AnonToolCorrKey(rawToolName string) string {
	norm := strings.TrimSpace(rawToolName)
	if norm == "" {
		return ""
	}
	return "k-" + sha256Hex12("anon-tool:"+norm)
}

func hasReservedToolCallPrefix(s string) bool {
	low := strings.ToLower(s)
	return strings.HasPrefix(low, "__hud_anon:") ||
		strings.HasPrefix(low, "call-") ||
		strings.HasPrefix(low, "ext-") ||
		strings.HasPrefix(low, "pi-call-")
}

func isCleanSafeToolCallID(norm string) bool {
	if norm == "" || len(norm) > 128 || hasReservedToolCallPrefix(norm) {
		return false
	}
	if strings.HasPrefix(strings.ToLower(norm), "mcp__") {
		return false
	}
	if RedactText(norm) != norm {
		return false
	}
	if strings.Contains(norm, "://") || strings.Contains(norm, "//") ||
		strings.ContainsAny(norm, " \t\r\n?#@=&*\"'\\/") {
		return false
	}
	for _, r := range norm {
		if !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') ||
			r == '.' || r == '_' || r == ':' || r == '-') {
			return false
		}
	}
	return true
}

// SanitizeExternalToolCallID sanitizes an untrusted external tool/agent call ID at the ingestion boundary:
//   - inputs colliding with internal reserved prefixes (__hud_anon:, call-, ext-, pi-call-) escape to ext-<12hex>;
//   - clean non-reserved IDs pass through verbatim;
//   - sensitive/URL/malformed IDs hash deterministically to call-<12hex>.
func SanitizeExternalToolCallID(rawID string) string {
	norm := strings.TrimSpace(SanitizeText(strings.NewReplacer("\r", " ", "\n", " ", "\t", " ").Replace(rawID)))
	if norm == "" {
		return ""
	}
	if hasReservedToolCallPrefix(norm) {
		return "ext-" + sha256Hex12("ext-tool:"+norm)
	}
	if isCleanSafeToolCallID(norm) {
		return norm
	}
	return "call-" + sha256Hex12("tool:"+norm)
}

// EnsureInternalToolCallIDSanitized idempotently validates an already-sanitized internal tool/agent call ID
// without double-escaping valid reserved tokens, falling back to SanitizeExternalToolCallID if dirty.
func EnsureInternalToolCallIDSanitized(rawID string) string {
	norm := strings.TrimSpace(SanitizeText(strings.NewReplacer("\r", " ", "\n", " ", "\t", " ").Replace(rawID)))
	if norm == "" {
		return ""
	}
	if hasReservedToolCallPrefix(norm) {
		if reValidInternalToolCallID.MatchString(norm) && RedactText(norm) == norm {
			return norm
		}
		return SanitizeExternalToolCallID(norm)
	}
	if isCleanSafeToolCallID(norm) {
		return norm
	}
	return SanitizeExternalToolCallID(norm)
}
