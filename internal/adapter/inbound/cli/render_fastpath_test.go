package cli_test

import (
	"bytes"
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/FlameMida/agent-hud/internal/adapter/inbound/cli"
)

// renderFastPathHosts lists every registered host with a payload the host's normalizer can read a
// model name from. Each model name is unique to its host, so a render that went through the wrong
// normalizer shows a different string instead of coincidentally matching.
var renderFastPathHosts = []struct {
	host    string
	payload func(ws string) string
	model   string
}{
	{"claude", func(ws string) string {
		return `{"model":{"display_name":"FastPathClaude","id":"claude-x"},"workspace":{"current_dir":` + jsonStr(ws) + `},"cost":{"total_cost_usd":0.5}}`
	}, "FastPathClaude"},
	{"agy", func(ws string) string {
		return `{"model":{"display_name":"FastPathAgy","id":"agy-x"},"cwd":` + jsonStr(ws) + `}`
	}, "FastPathAgy"},
	{"pi", func(ws string) string {
		return `{"session_id":"pi-fastpath","cwd":` + jsonStr(ws) + `,"terminal_width":100,"model":{"provider":"anthropic","id":"pi-x","display_name":"FastPathPi"},"context":{"used_tokens":100000,"max_tokens":1000000,"used_percentage":10}}`
	}, "FastPathPi"},
	{"codex", func(ws string) string {
		return `{"app":{"cli_version":"0.174.0"},"thread":{"id":"t1","model":{"display_name":"FastPathCodex","id":"codex-x","provider":"openai"},"workspace":{"cwd":` + jsonStr(ws) + `},"usage":{"context":{"used_tokens":10000,"context_window_size":100000,"used_percentage":10}}}}`
	}, "FastPathCodex"},
	{"kimi", func(ws string) string {
		return `{"model":"FastPathKimi","cwd":` + jsonStr(ws) + `,"gitBranch":"main","contextUsage":0.42,"contextTokens":110000,"maxContextTokens":262144}`
	}, "FastPathKimi"},
	{"qwen", func(ws string) string {
		return `{"model":{"display_name":"FastPathQwen","id":"qwen-x"},"workspace":{"current_dir":` + jsonStr(ws) + `},"context_window":{"context_window_size":262144,"used_percentage":12.5}}`
	}, "FastPathQwen"},
	{"cursor", func(ws string) string {
		return `{"model":{"display_name":"FastPathCursor","id":"cursor-x"},"workspace":{"current_dir":` + jsonStr(ws) + `},"context_window":{"context_window_size":200000,"used_percentage":33}}`
	}, "FastPathCursor"},
	{"grok", func(ws string) string {
		return `{"model":{"id":"grok-x","display_name":"FastPathGrok"},"workspace":{"current_dir":` + jsonStr(ws) + `},"context_window":{"context_window_size":256000,"used_percentage":7}}`
	}, "FastPathGrok"},
	{"copilot", func(ws string) string {
		return `{"model":{"display_name":"FastPathCopilot","id":"copilot-x"},"workspace":{"current_dir":` + jsonStr(ws) + `},"context_window":{"context_window_size":200000,"used_percentage":21.4}}`
	}, "FastPathCopilot"},
}

func jsonStr(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

// renderFastPathForms are the --host spellings and orderings that used to make the fast path and
// the real flag parse disagree. `h` is the host under test and `o` a different one.
func renderFastPathForms(h, o string) []struct {
	name string
	args []string
} {
	return []struct {
		name string
		args []string
	}{
		{"plain", []string{"--host", h}},
		{"equals", []string{"--host=" + h}},
		{"single dash", []string{"-host", h}},
		{"upper case", []string{"--host", strings.ToUpper(h)}},
		{"with other flags", []string{"--width", "80", "--host", h, "--format", "ansi"}},
		{"same host twice", []string{"--host", h, "--host", h}},
		{"other then host", []string{"--host", o, "--host", h}},
		{"host then other", []string{"--host", h, "--host", o}},
		{"equals other then host", []string{"--host=" + o, "-host=" + h}},
		{"host then other flag as value", []string{"--host", h, "--host", "--width"}},
		{"host then empty equals then other", []string{"--host", h, "--host=", o}},
		{"other then host without value", []string{"--host", o, "--host"}},
		{"host then terminator then other", []string{"--host", h, "--", "--host", o}},
		{"terminator then host", []string{"--", "--host", h}},
		{"positional then host", []string{"positional", "--host", h}},
		{"unknown flag then host", []string{"--bogus", "--host", h}},
		{"unknown flag with value then host", []string{"--bogus=1", "--host", h}},
		{"host then unknown flag then other", []string{"--host=" + h, "--bogus", "--host", o}},
		{"host then positional then other", []string{"--host", h, "extra", "--host", o}},
		{"host is last arg", []string{"--host"}},
	}
}

// runRenderWith runs `render <args>` through a fresh runner and returns its exit code and output.
// HOME and PWD are the shared workspace directory so the `project` segment, which prints the
// working directory's base name, is identical for both runners; config, cache and data get a
// per-run XDG directory so the two share no ledger, quota snapshot or session snapshot and the
// comparison is order-independent.
func runRenderWith(t *testing.T, payloadTmpl func(ws string) string, ws string, args []string, fast bool) (int, string) {
	t.Helper()
	env := commandHostCLIEnv(t, ws)
	scratch := t.TempDir()
	env["XDG_CONFIG_HOME"] = filepath.Join(scratch, "cfg")
	env["XDG_CACHE_HOME"] = filepath.Join(scratch, "cache")
	env["XDG_DATA_HOME"] = filepath.Join(scratch, "data")
	var out, errBuf bytes.Buffer
	argv := append([]string{"render"}, args...)
	argv = append(argv, "--format", "ansi")
	stdin := strings.NewReader(payloadTmpl(ws))
	if fast {
		return cli.Run(context.Background(), argv, stdin, &out, &errBuf, env), out.String()
	}
	return cli.NewDefaultRunner(env).Run(context.Background(), argv, stdin, &out, &errBuf, env), out.String()
}

// TestCLIRenderFastPathMatchesDefaultRunner pins the P2-I bug class end to end. cli.Run picks the
// single normalizer the fast runner builds from a pre-parse of --host, while runRender resolves the
// flag with the flag package; the default runner has every normalizer and is correct by
// construction. For every registered host and every flag form, the fast path must produce exactly
// the default runner's output and exit code. Before the fix `--host kimi --host qwen` rendered the
// generic `model:--` line because the fast runner preloaded kimi while runRender asked for qwen,
// and `render positional --host kimi` preloaded kimi while runRender kept the claude default.
func TestCLIRenderFastPathMatchesDefaultRunner(t *testing.T) {
	other := "kimi"
	ws := t.TempDir()
	for _, tc := range renderFastPathHosts {
		for _, f := range renderFastPathForms(tc.host, other) {
			t.Run(tc.host+"/"+f.name, func(t *testing.T) {
				fastCode, fastOut := runRenderWith(t, tc.payload, ws, f.args, true)
				defCode, defOut := runRenderWith(t, tc.payload, ws, f.args, false)
				if fastCode != 0 || defCode != 0 {
					t.Fatalf("render exit codes: fast=%d default=%d, want 0 (status lines must never fail)", fastCode, defCode)
				}
				if fastOut != defOut {
					t.Fatalf("fast path diverged from the default runner on 'render %s':\n fast:    %q\n default: %q", strings.Join(f.args, " "), stripANSI(fastOut), stripANSI(defOut))
				}
			})
		}
	}
}

// TestCLIRenderFastPathReachesTheNamedHost is the fixture guard for the test above: wherever
// --host is actually applied, the fast path must surface the host's model name. Without this, a
// payload the host cannot read would make both runners render the same generic line and the
// equivalence test would pass vacuously.
func TestCLIRenderFastPathReachesTheNamedHost(t *testing.T) {
	ws := t.TempDir()
	for _, tc := range renderFastPathHosts {
		for _, args := range [][]string{
			{"--host", tc.host},
			{"--host=" + tc.host},
			{"-host", tc.host},
			{"--width", "80", "--host", strings.ToUpper(tc.host)},
			// The reviewer's exact symptom: a repeated --host, last one wins.
			{"--host", "claude", "--host", tc.host},
		} {
			t.Run(tc.host+"/"+strings.Join(args, " "), func(t *testing.T) {
				_, fastOut := runRenderWith(t, tc.payload, ws, args, true)
				if plain := stripANSI(fastOut); !strings.Contains(plain, tc.model) {
					t.Fatalf("render %s: payload ignored through the fast path, rendered %q", strings.Join(args, " "), strings.TrimSpace(plain))
				}
			})
		}
	}
}
