package cli

import (
	"flag"
	"io"
	"sort"
	"strings"
	"testing"
)

// hostAsFlagPackageSeesIt resolves --host exactly the way runRender does: an independent
// flag.FlagSet with the same five flags, and the same ToLower(TrimSpace) that RenderService
// applies before its normalizer lookup. It deliberately does NOT reuse newRenderFlags, so this
// test compares two parsers rather than one parser with itself.
func hostAsFlagPackageSeesIt(args []string) string {
	fs := flag.NewFlagSet("render", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	host := fs.String("host", "claude", "")
	fs.Int("width", 0, "")
	fs.String("config", "", "")
	fs.String("locale", "", "")
	fs.String("format", "", "")
	_ = fs.Parse(args)
	return strings.ToLower(strings.TrimSpace(*host))
}

// hostFlagArgvForms is the table of --host spellings and orderings the fast path has to agree
// with the flag package on. Every entry is run for every registered host (see registeredHostIDs).
func hostFlagArgvForms(host, other string) []struct {
	name string
	args []string
} {
	return []struct {
		name string
		args []string
	}{
		{"plain host", []string{"--host", host}},
		{"equals form", []string{"--host=" + host}},
		{"single dash equals", []string{"-host=" + host}},
		{"single dash space", []string{"-host", host}},
		{"upper case", []string{"--host", strings.ToUpper(host)}},
		{"surrounding spaces", []string{"--host= " + host + " "}},
		{"other flags around", []string{"--width", "80", "--host", host, "--format", "uitree"}},
		{"last occurrence wins", []string{"--host", other, "--host", host}},
		{"last occurrence wins mixed form", []string{"--host=" + other, "-host", host}},
		{"same host twice", []string{"--host", host, "--host", host}},
		{"host then other", []string{"--host", host, "--host", other}},
		{"host then other flag as value", []string{"--host", host, "--host", "--width"}},
		{"host then empty equals then positional", []string{"--host", host, "--host=", other}},
		{"last occurrence has no value", []string{"--host", other, "--host"}},
		{"host then terminator then host", []string{"--host", host, "--", "--host", other}},
		{"terminator then host", []string{"--", "--host", host}},
		{"positional before host", []string{"positional", "--host", host}},
		{"positional then equals host", []string{"x", "--host=" + host}},
		{"unknown flag before host", []string{"--bogus", "--host", host}},
		{"unknown flag with value before host", []string{"--bogus=1", "--host", host}},
		{"host then unknown flag then host", []string{"--host=" + host, "--bogus", "--host", other}},
		{"host then single dash unknown flag then host", []string{"--host=" + host, "-bogus", "--host", other}},
		{"host then positional then host", []string{"--host", host, "extra", "--host", other}},
		{"boolean-ish value", []string{"--host=true"}},
		{"empty host", []string{"--host", ""}},
		{"host is last arg", []string{"--host"}},
		{"host is last arg equals empty", []string{"--host="}},
		{"not a flag", []string{"--hostname", host}},
	}
}

// registeredHostIDs lists every host in the registry in a stable order (map iteration is random).
func registeredHostIDs() []string {
	ids := make([]string, 0, len(hostNormalizers))
	for id := range hostNormalizers {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

// TestExtractHostFlagAgreesWithFlagPackage pins the P2-I bug class: cli.Run pre-parses --host
// with extractHostFlag to pick the single normalizer the fast runner builds, while runRender
// resolves the same flag with the flag package. If the two disagree the fast runner holds the
// wrong normalizer and render silently degrades to a generic `model:--` line (seen with
// `render --host kimi --host qwen`: the hand scanner took the first, flag.Parse the last).
//
// The invariant is therefore not "same string" but: extractHostFlag returns either exactly the
// host flag.Parse produces, or "" — which makes the fast runner fall back to the full normalizer
// set, i.e. the behavior of the default runner. It must never return a *different concrete* host.
func TestExtractHostFlagAgreesWithFlagPackage(t *testing.T) {
	ids := registeredHostIDs()
	if len(ids) == 0 {
		t.Fatal("hostNormalizers is empty")
	}
	for _, host := range ids {
		other := ids[0]
		if other == host {
			other = ids[len(ids)-1]
		}
		for _, tc := range hostFlagArgvForms(host, other) {
			t.Run(host+"/"+tc.name, func(t *testing.T) {
				got := extractHostFlag(tc.args)
				if got == "" {
					return // full normalizer set: always correct
				}
				if want := hostAsFlagPackageSeesIt(tc.args); got != want {
					t.Fatalf("extractHostFlag(%q) = %q but flag.Parse yields %q: the fast runner would preload the wrong normalizer", tc.args, got, want)
				}
			})
		}
	}
}

// TestExtractHostFlagUsesHostRegistry guards the merge with the branch that hard-codes the
// original four hosts: every host in hostNormalizers must resolve to a concrete id so it keeps
// the single-normalizer fast path. A host the registry lists but extractHostFlag returns "" for
// still renders correctly (the full set is loaded), so a regression here would be silent.
func TestExtractHostFlagUsesHostRegistry(t *testing.T) {
	ids := registeredHostIDs()
	for _, host := range ids {
		for _, args := range [][]string{
			{"--host", host},
			{"--host=" + host},
			{"-host", strings.ToUpper(host)},
			{"--width", "120", "--host", host, "--format", "ansi"},
		} {
			if got := extractHostFlag(args); got != host {
				t.Errorf("extractHostFlag(%q) = %q, want %q (registered hosts must keep the single-host fast path)", args, got, host)
			}
		}
	}
}

// TestExtractHostFlagKeepsFastPathForCommonInvocations: the point of the fast runner is to build
// ONE normalizer on every statusline refresh, so the common invocations must resolve to a
// concrete host rather than falling back to the full set.
func TestExtractHostFlagKeepsFastPathForCommonInvocations(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want string
	}{
		{nil, "claude"},
		{[]string{"--width", "80"}, "claude"},
		{[]string{"--host", "claude"}, "claude"},
		{[]string{"--host=kimi"}, "kimi"},
		{[]string{"--width", "120", "--host", "Qwen"}, "qwen"},
	} {
		if got := extractHostFlag(tc.args); got != tc.want {
			t.Errorf("extractHostFlag(%q) = %q, want %q (hot path must stay single-host)", tc.args, got, tc.want)
		}
	}
}
