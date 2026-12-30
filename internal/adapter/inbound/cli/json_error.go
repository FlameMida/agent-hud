package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/FlameMida/agent-hud/internal/domain/layout"
)

// valueTakingFlags lists every flag name across all CLI commands that consumes
// the immediately following argument token when passed without '='.
var valueTakingFlags = map[string]struct{}{
	"host":             {},
	"width":            {},
	"config":           {},
	"locale":           {},
	"hud-locale":       {},
	"format":           {},
	"preset":           {},
	"theme":            {},
	"icons":            {},
	"session":          {},
	"cwd":              {},
	"from-version":     {},
	"expected-version": {},
	"expected-sha256":  {},
	"hosts":            {},
	"replace-hosts":    {},
	"path-style":       {},
	"value-format":     {},
	"bar-style":        {},
	"currency":         {},
	"package-dir":      {},
	"target":           {},
	"scope":            {},
	"purge":            {},
	"expected-run-id":  {},
	"set":              {},
	"unset":            {},
	"patch-json":       {},
}

// compatLongFlags lists every supported legacy single-dash long flag name
// (both boolean and value-taking) eligible for single-dash to double-dash normalization.
var compatLongFlags = map[string]struct{}{
	"verbose":           {},
	"popup":             {},
	"version":           {},
	"help":              {},
	"json":              {},
	"plain":             {},
	"sessions":          {},
	"fix":               {},
	"check":             {},
	"force":             {},
	"background":        {},
	"post-apply":        {},
	"offline":           {},
	"detect":            {},
	"apply":             {},
	"no-install-binary": {},
	"no-modify-path":    {},
	"no-skill":          {},
	"replace":           {},
	"plan":              {},
	"purge-cache":       {},
	"purge-config":      {},
	"purge-pi-package":  {},
	"purge-binary":      {},
	"confirm-purge":     {},
	"resume":            {},
	"project":           {},
	"wizard":            {},
	"patch-stdin":       {},
	"dry-run":           {},
	"no-descriptions":   {},
	"host":              {},
	"width":             {},
	"config":            {},
	"locale":            {},
	"hud-locale":        {},
	"format":            {},
	"preset":            {},
	"theme":             {},
	"icons":             {},
	"session":           {},
	"cwd":               {},
	"from-version":      {},
	"expected-version":  {},
	"expected-sha256":   {},
	"hosts":             {},
	"replace-hosts":     {},
	"path-style":        {},
	"value-format":      {},
	"bar-style":         {},
	"currency":          {},
	"package-dir":       {},
	"target":            {},
	"scope":             {},
	"purge":             {},
	"expected-run-id":   {},
	"set":               {},
	"unset":             {},
	"patch-json":        {},
}

func splitFlagToken(tok string) (name, val string, hasEq bool) {
	if idx := strings.IndexByte(tok, '='); idx >= 0 {
		return tok[:idx], tok[idx+1:], true
	}
	return tok, "", false
}

func isValueFlagName(bare string) bool {
	_, ok := valueTakingFlags[bare]
	return ok
}

func isKnownCompatLongFlag(bare string) bool {
	_, ok := compatLongFlags[bare]
	return ok
}

func isValueTakingFlagToken(tok string) bool {
	name, _, hasEq := splitFlagToken(tok)
	if hasEq || !strings.HasPrefix(name, "-") || name == "-" || name == "--" {
		return false
	}
	bare := strings.TrimPrefix(name, "--")
	if bare == name {
		bare = strings.TrimPrefix(name, "-")
	}
	return isValueFlagName(bare)
}

// wantsJSONEnvelope scans CLI tokens with awareness of '--' terminators,
// value-taking flags (so flag-shaped values such as '--session --json' are never
// misread as JSON flags), and full strconv.ParseBool semantics where the last
// valid assignment wins.
func wantsJSONEnvelope(args []string) bool {
	want := false
	for i := 0; i < len(args); i++ {
		tok := args[i]
		if tok == "--" {
			break
		}
		if tok == "--json" || tok == "-json" {
			want = true
			continue
		}
		if strings.HasPrefix(tok, "--json=") || strings.HasPrefix(tok, "-json=") {
			_, val, _ := splitFlagToken(tok)
			if b, err := strconv.ParseBool(val); err == nil {
				want = b
			}
			continue
		}
		if isValueTakingFlagToken(tok) {
			i++
		}
	}
	return want
}

func hasJSONFlag(args []string) bool {
	return wantsJSONEnvelope(args)
}

func writeJSONError(stdout io.Writer, code, msg string) {
	if stdout == nil {
		return
	}
	payload := map[string]any{
		"ok":        false,
		"errorCode": code,
		"error":     layout.RedactText(msg),
	}
	enc, _ := json.Marshal(payload)
	_, _ = fmt.Fprintln(stdout, string(enc))
}
