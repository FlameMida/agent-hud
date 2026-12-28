package semver_test

import (
	"testing"

	"github.com/FlameMida/agent-hud/internal/domain/semver"
)

func TestSemverParseAndCompare200(t *testing.T) {
	// Parse valid versions.
	v, ok := semver.Parse("v2.0.3-rc.2+build.123")
	if !ok || v.Major != 2 || v.Minor != 0 || v.Patch != 3 || len(v.Prerelease) != 2 || v.Prerelease[0] != "rc" || v.Prerelease[1] != "2" {
		t.Fatalf("Parse valid = (%+v, %v)", v, ok)
	}

	// Reject non-semver values.
	for _, bad := range []string{"", "dev", "2.0", "2.0.3.4", "vv2.0.3", "01.0.0", "2.0.3-", "2.0.3+", "2.0.3-rc.01", "v-1.0.0"} {
		if _, ok := semver.Parse(bad); ok {
			t.Fatalf("Parse(%q) = true, want false", bad)
		}
	}

	// SemVer 2.0.0 ordering including numeric prerelease comparison and +build stripping.
	cmpCases := []struct {
		a, b string
		want int
	}{
		{"v2.0.2", "2.0.3", -1},
		{"2.0.3", "v2.0.2", 1},
		{"v2.0.3+abc", "2.0.3+xyz", 0},
		{"2.0.3-rc.2", "2.0.3-rc.10", -1},
		{"2.0.3-rc.10", "2.0.3", -1},
		{"2.0.3-1", "2.0.3-alpha", -1},
		{"2.0.3-alpha", "2.0.3-alpha.1", -1},
		{"2.0.3-alpha.1", "2.0.3-alpha.beta", -1},
		{"2.0.3-beta", "2.0.3-beta.2", -1},
		{"2.0.3-beta.2", "2.0.3-beta.11", -1},
		{"2.0.3-beta.11", "2.0.3-rc.1", -1},
		{"2.0.3-rc.1", "2.0.3", -1},
	}
	for _, tc := range cmpCases {
		got, ok := semver.Compare(tc.a, tc.b)
		if !ok || got != tc.want {
			t.Fatalf("Compare(%q, %q) = (%d, %v), want (%d, true)", tc.a, tc.b, got, ok, tc.want)
		}
	}

	// Incomparable non-semver returns (_, false).
	if _, ok := semver.Compare("dev", "2.0.3"); ok {
		t.Fatalf("Compare(dev, 2.0.3) unexpectedly comparable")
	}
	if _, ok := semver.Compare("2.0.3", ""); ok {
		t.Fatalf("Compare(2.0.3, empty) unexpectedly comparable")
	}

	// IsStableTag: strict ^v[0-9]+\.[0-9]+\.[0-9]+$.
	for _, good := range []string{"v0.0.1", "v2.0.3", "v10.20.30"} {
		if !semver.IsStableTag(good) {
			t.Fatalf("IsStableTag(%q) = false, want true", good)
		}
	}
	for _, bad := range []string{"2.0.3", "v2.0.3-rc.1", "v2.0.3+build", "v2.0", "dev", " v2.0.3 "} {
		if semver.IsStableTag(bad) {
			t.Fatalf("IsStableTag(%q) = true, want false", bad)
		}
	}
}
