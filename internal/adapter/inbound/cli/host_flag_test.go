package cli

import (
	"bytes"
	"flag"
	"io"
	"strings"
	"testing"
)

// cli.Run pre-parses --host with extractHostFlag to decide which single host
// normalizer the fast runner should build, while runRender later resolves the
// same flag with the standard flag package. If the two ever disagree the fast
// runner has the wrong normalizer and render silently degrades (seen with
// `render -- --host pi`: flag stops at `--`, the hand scanner did not).
//
// The invariant is therefore not "same string" but: extractHostFlag returns
// either exactly the host flag.Parse will produce, or "" — which makes the fast
// runner fall back to the full normalizer set, i.e. the behaviour of the
// default runner. It must never return a *different concrete* host.

// hostAsFlagPackageSeesIt resolves --host exactly the way runRender does: the
// same flag set, and the same ToLower(TrimSpace()) that RenderService applies
// before its normalizer lookup.
func hostAsFlagPackageSeesIt(args []string) string {
	fs := flag.NewFlagSet("render", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	host := fs.String("host", "claude", "")
	// Register the sibling flags runRender defines so that parsing stops at the
	// same place it would in the real command (an unknown flag aborts parsing).
	fs.Int("width", 0, "")
	fs.String("config", "", "")
	fs.String("locale", "", "")
	fs.String("format", "", "")
	_ = fs.Parse(args)
	return strings.ToLower(strings.TrimSpace(*host))
}

func TestExtractHostFlagAgreesWithFlagPackage(t *testing.T) {
	cases := []struct {
		name string
		args []string
	}{
		{"no args", nil},
		{"plain host", []string{"--host", "pi"}},
		{"equals form", []string{"--host=pi"}},
		{"single dash equals", []string{"-host=pi"}},
		{"single dash space", []string{"-host", "pi"}},
		{"case insensitive", []string{"--host", "PI"}},
		{"surrounding spaces", []string{"--host= pi "}},
		{"last occurrence wins", []string{"--host", "pi", "--host", "codex"}},
		{"last occurrence wins (mixed form)", []string{"--host=pi", "--host", "agy"}},
		{"other flags around", []string{"--width", "80", "--host", "agy", "--format", "uitree"}},
		{"unknown host", []string{"--host", "cursor"}},
		{"empty host", []string{"--host", ""}},
		{"double dash before host", []string{"--", "--host", "pi"}},
		{"double dash between", []string{"--host", "pi", "--", "--host", "codex"}},
		{"value looks like a flag", []string{"--host", "--width"}},
		{"host is last arg", []string{"--host"}},
		{"host is last arg equals empty", []string{"--host="}},
		{"boolean-ish value", []string{"--host=true"}},
		// flag.Parse stops at the first non-flag argument and at the first
		// unknown flag; a --host after that point is never applied by runRender.
		{"positional before host", []string{"positional", "--host", "pi"}},
		{"positional then equals host", []string{"x", "--host=pi"}},
		{"unknown flag before host", []string{"--bogus", "--host", "pi"}},
		{"host then unknown flag then host", []string{"--host=pi", "--bogus", "--host", "codex"}},
		{"host then single-dash unknown flag then host", []string{"--host=pi", "-bogus", "--host", "codex"}},
		{"host then positional then host", []string{"--host", "pi", "extra", "--host", "codex"}},
		{"unknown flag with value then host", []string{"--bogus=1", "--host", "pi"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := extractHostFlag(tc.args)
			want := hostAsFlagPackageSeesIt(tc.args)
			if got == "" {
				return // full normalizer set: always correct
			}
			if got != want {
				t.Fatalf("extractHostFlag(%q) = %q but flag.Parse yields %q: fast runner would preload the wrong normalizer", tc.args, got, want)
			}
		})
	}
}

func TestExtractHostFlagKeepsFastPathForCommonInvocations(t *testing.T) {
	// The point of the fast runner is to build ONE normalizer on the hot path.
	// These invocations must therefore resolve to a concrete host, not "".
	for _, tc := range []struct {
		args []string
		want string
	}{
		{nil, "claude"},
		{[]string{"--width", "80"}, "claude"},
		{[]string{"--host", "claude"}, "claude"},
		{[]string{"--host=pi"}, "pi"},
		{[]string{"--width", "120", "--host", "Codex"}, "codex"},
	} {
		if got := extractHostFlag(tc.args); got != tc.want {
			t.Errorf("extractHostFlag(%q) = %q, want %q (hot path must stay single-host)", tc.args, got, tc.want)
		}
	}
}

func TestFastRunnerPreloadsHostThatRenderWillUse(t *testing.T) {
	// End-to-end through the real fast runner: whenever flag.Parse stops before
	// --host (a `--`, a positional argument, or an unknown flag), the fast
	// runner must render exactly like the default (full-map) runner does.
	payload := `{"model":{"display_name":"Opus"},"workspace":{"current_dir":"/tmp"},"cost":{"total_cost_usd":0.5}}`
	env := map[string]string{"HOME": t.TempDir(), "XDG_CONFIG_HOME": t.TempDir(), "XDG_DATA_HOME": t.TempDir(), "XDG_CACHE_HOME": t.TempDir()}

	render := func(runner *Runner, args []string) string {
		var out, errb bytes.Buffer
		runner.Run(t.Context(), append([]string{"render"}, args...), strings.NewReader(payload), &out, &errb, env)
		return out.String()
	}
	for _, args := range [][]string{
		{"--", "--host", "pi"},
		{"positional", "--host", "pi"},
		{"--host=pi", "--bogus", "--host", "codex"},
	} {
		full := render(NewDefaultRunner(env), args)
		fast := render(newFastRenderRunner(env, extractHostFlag(args), false), args)
		if fast != full || fast == "" {
			t.Errorf("fast runner diverged from the default runner on 'render %s':\n default: %q\n fast:    %q", strings.Join(args, " "), full, fast)
		}
		if !strings.Contains(full, "Opus") {
			t.Errorf("default runner did not render the model name for 'render %s' (test fixture is wrong): %q", strings.Join(args, " "), full)
		}
	}
}
