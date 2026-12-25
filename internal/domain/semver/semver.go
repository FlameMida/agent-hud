package semver

import (
	"strconv"
	"strings"
)

// Version represents a strictly parsed SemVer 2.0.0 version (build metadata stripped per precedence rules).
type Version struct {
	Major      int
	Minor      int
	Patch      int
	Prerelease []string
}

func isAllDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func parseNonNegStrictInt(s string) (int, bool) {
	if !isAllDigits(s) {
		return 0, false
	}
	if len(s) > 1 && s[0] == '0' {
		return 0, false
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < 0 {
		return 0, false
	}
	return n, true
}

func isValidIdent(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || c == '-') {
			return false
		}
	}
	return true
}

// Parse parses a strict SemVer 2.0.0 version string with optional leading 'v'.
// Non-semver strings (such as "dev" or "") return (Version{}, false).
func Parse(raw string) (Version, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return Version{}, false
	}
	if strings.HasPrefix(s, "v") {
		s = s[1:]
	}
	if s == "" {
		return Version{}, false
	}

	// Strip optional +build metadata (must be non-empty valid dot-separated identifiers if '+' is present).
	if plus := strings.IndexByte(s, '+'); plus >= 0 {
		build := s[plus+1:]
		if build == "" {
			return Version{}, false
		}
		for _, part := range strings.Split(build, ".") {
			if !isValidIdent(part) {
				return Version{}, false
			}
		}
		s = s[:plus]
	}

	var preParts []string
	if dash := strings.IndexByte(s, '-'); dash >= 0 {
		pre := s[dash+1:]
		if pre == "" {
			return Version{}, false
		}
		parts := strings.Split(pre, ".")
		for _, p := range parts {
			if !isValidIdent(p) {
				return Version{}, false
			}
			// Numeric prerelease identifiers must not include leading zeros.
			if isAllDigits(p) && len(p) > 1 && p[0] == '0' {
				return Version{}, false
			}
		}
		preParts = parts
		s = s[:dash]
	}

	core := strings.Split(s, ".")
	if len(core) != 3 {
		return Version{}, false
	}
	maj, ok1 := parseNonNegStrictInt(core[0])
	min, ok2 := parseNonNegStrictInt(core[1])
	pat, ok3 := parseNonNegStrictInt(core[2])
	if !ok1 || !ok2 || !ok3 {
		return Version{}, false
	}

	return Version{
		Major:      maj,
		Minor:      min,
		Patch:      pat,
		Prerelease: preParts,
	}, true
}

// Compare compares two strict SemVer 2.0.0 strings per §11 precedence rules.
// Returns (-1, true) if a < b, (0, true) if a == b, (1, true) if a > b, or (0, false) if either is invalid.
func Compare(a, b string) (int, bool) {
	va, okA := Parse(a)
	vb, okB := Parse(b)
	if !okA || !okB {
		return 0, false
	}
	if va.Major != vb.Major {
		return cmpInt(va.Major, vb.Major), true
	}
	if va.Minor != vb.Minor {
		return cmpInt(va.Minor, vb.Minor), true
	}
	if va.Patch != vb.Patch {
		return cmpInt(va.Patch, vb.Patch), true
	}

	// Normal release has higher precedence than any pre-release.
	if len(va.Prerelease) == 0 && len(vb.Prerelease) == 0 {
		return 0, true
	}
	if len(va.Prerelease) == 0 {
		return 1, true
	}
	if len(vb.Prerelease) == 0 {
		return -1, true
	}

	n := len(va.Prerelease)
	if len(vb.Prerelease) < n {
		n = len(vb.Prerelease)
	}
	for i := 0; i < n; i++ {
		pa, pb := va.Prerelease[i], vb.Prerelease[i]
		if pa == pb {
			continue
		}
		numA, isNumA := parseNonNegStrictInt(pa)
		numB, isNumB := parseNonNegStrictInt(pb)
		switch {
		case isNumA && isNumB:
			return cmpInt(numA, numB), true
		case isNumA && !isNumB:
			// Numeric identifiers always have lower precedence than non-numeric identifiers.
			return -1, true
		case !isNumA && isNumB:
			return 1, true
		default:
			if pa < pb {
				return -1, true
			}
			return 1, true
		}
	}
	return cmpInt(len(va.Prerelease), len(vb.Prerelease)), true
}

// IsStableTag reports whether tag strictly matches ^v[0-9]+\.[0-9]+\.[0-9]+$ with valid SemVer core numbers
// (no whitespace, no prerelease, no build metadata).
func IsStableTag(tag string) bool {
	if !strings.HasPrefix(tag, "v") || strings.TrimSpace(tag) != tag {
		return false
	}
	if strings.ContainsAny(tag, "-+") {
		return false
	}
	v, ok := Parse(tag)
	return ok && len(v.Prerelease) == 0
}

func cmpInt(a, b int) int {
	if a < b {
		return -1
	}
	if a > b {
		return 1
	}
	return 0
}
