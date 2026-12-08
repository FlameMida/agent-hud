package cli_test

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rivo/uniseg"

	"github.com/FlameMida/agent-hud/internal/adapter/inbound/cli"
	"github.com/FlameMida/agent-hud/internal/port"
)

// commandHostCLIEnv isolates every host-specific config location so the test never touches the
// developer's real settings, and leaves no host "detected" until the test creates its file.
func commandHostCLIEnv(t *testing.T, home string) map[string]string {
	return map[string]string{
		"HOME":                home,
		"USERPROFILE":         home,
		"XDG_CONFIG_HOME":     filepath.Join(home, "cfg"),
		"XDG_CACHE_HOME":      filepath.Join(home, "cache"),
		"XDG_DATA_HOME":       filepath.Join(home, "data"),
		"PATH":                "",
		"PWD":                 home,
		"CODEX_HOME":          filepath.Join(home, "codex-home"),
		"PI_CODING_AGENT_DIR": "",
		"KIMI_CODE_HOME":      "",
		"QWEN_HOME":           "",
		"CURSOR_CONFIG_DIR":   "",
		"GROK_HOME":           "",
		"COPILOT_HOME":        "",
		"AGENT_HUD_SOCKET":    newTestCLISocketPath(t, "ahcmd"),
	}
}

type commandHostCase struct {
	host        string
	settingsRel string // relative to XDG_CONFIG_HOME for cursor, otherwise to HOME
	payload     string // realistic stdin payload for `render --host <id>`
	// renderMustContain is plain text (after ANSI stripping) that proves the model reached the HUD.
	renderMustContain string
	// foreignDoc is a pre-existing settings file owned by a third-party status line tool.
	foreignDoc    string
	foreignCmd    string
	usesXDGConfig bool
}

func commandHostCases(home string) []commandHostCase {
	q := func(s string) string { b, _ := json.Marshal(s); return string(b) }
	return []commandHostCase{
		{
			host: "kimi", settingsRel: ".kimi-code/tui.toml",
			// Kimi's payload is flat camelCase; snake_case keys would be silently ignored (0% context).
			payload:           `{"model":"kimi-k2-thinking","cwd":` + q(home) + `,"gitBranch":"main","permissionMode":"manual","planMode":false,"contextUsage":0.42,"contextTokens":110000,"maxContextTokens":262144,"sessionId":"s-kimi","version":"2.9.1"}`,
			renderMustContain: "kimi-k2-thinking",
			foreignDoc:        "# Kimi TUI\n[status_line]\ncommand = \"/usr/local/bin/other-hud --kimi\"\nitems = [\"model\"]\n",
			foreignCmd:        "/usr/local/bin/other-hud --kimi",
		},
		{
			host: "qwen", settingsRel: ".qwen/settings.json",
			payload:           `{"session_id":"s-qwen","version":"0.29.6","model":{"display_name":"Qwen3-Coder","id":"qwen3-coder"},"workspace":{"current_dir":` + q(home) + `},"context_window":{"context_window_size":262144,"used_percentage":12.5}}`,
			renderMustContain: "Qwen3-Coder",
			foreignDoc:        "{\n  \"theme\": \"dark\",\n  \"ui\": { \"showTips\": false, \"statusLine\": { \"type\": \"command\", \"command\": \"/usr/local/bin/other-hud\" } }\n}\n",
			foreignCmd:        "/usr/local/bin/other-hud",
		},
		{
			host: "cursor", settingsRel: "cursor/cli-config.json", usesXDGConfig: true,
			payload:           `{"session_id":"s-cursor","cwd":` + q(home) + `,"model":{"display_name":"Sonnet 4.5","id":"claude-sonnet-4-5"},"workspace":{"current_dir":` + q(home) + `},"permission_mode":"ask","render_width_chars":100,"context_window":{"context_window_size":200000,"used_percentage":33}}`,
			renderMustContain: "Sonnet 4.5",
			foreignDoc:        "{\n  \"version\": 1,\n  \"statusLine\": { \"type\": \"command\", \"command\": \"/usr/local/bin/other-hud\", \"padding\": 2 },\n  \"notifications\": { \"enabled\": true }\n}\n",
			foreignCmd:        "/usr/local/bin/other-hud",
		},
		{
			host: "grok", settingsRel: ".grok/config.toml",
			payload:           `{"session_id":"s-grok","cwd":` + q(home) + `,"model":{"id":"grok-4","display_name":"Grok 4.20"},"workspace":{"current_dir":` + q(home) + `,"repo_root":` + q(home) + `},"context_window":{"context_window_size":256000,"used_percentage":7},"trigger":"state"}`,
			renderMustContain: "Grok 4.20",
			foreignDoc:        "# Grok Build\n[ui.status_line]\ntype = \"command\"\ncommand = \"/usr/local/bin/other-hud --grok\"\n\n[ui]\ntheme = \"dark\"\n",
			foreignCmd:        "/usr/local/bin/other-hud --grok",
		},
		{
			host: "copilot", settingsRel: ".copilot/settings.json",
			payload:           `{"session_id":"s-copilot","cwd":` + q(home) + `,"model":{"display_name":"Claude Sonnet 4.5","id":"claude-sonnet-4-5"},"workspace":{"current_dir":` + q(home) + `},"context_window":{"context_window_size":200000,"used_percentage":21.4}}`,
			renderMustContain: "Claude Sonnet 4.5",
			foreignDoc:        "// Copilot CLI settings\n{\n  // keep this comment\n  \"statusLine\": { \"type\": \"command\", \"command\": \"/usr/local/bin/other-hud\" },\n  \"enableAutoUpdate\": true\n}\n",
			foreignCmd:        "/usr/local/bin/other-hud",
		},
	}
}

func (c commandHostCase) settingsPath(home string) string {
	if c.usesXDGConfig {
		return filepath.Join(home, "cfg", filepath.FromSlash(c.settingsRel))
	}
	return filepath.Join(home, filepath.FromSlash(c.settingsRel))
}

func readCLISettings(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(raw)
}

func runCLI(t *testing.T, env map[string]string, stdin string, args ...string) (int, string, string) {
	t.Helper()
	var out, errBuf bytes.Buffer
	code := cli.Run(context.Background(), args, strings.NewReader(stdin), &out, &errBuf, env)
	return code, out.String(), errBuf.String()
}

// TestCLICommandHostsEndToEnd drives every new command host through the real CLI surface:
// wire -> doctor -> render -> unwire, plus the foreign-statusLine protection contract (exit 3,
// byte-identical refusal, --replace backup, byte-exact restore).
func TestCLICommandHostsEndToEnd(t *testing.T) {
	for _, tc := range commandHostCases("/home") {
		t.Run(tc.host, func(t *testing.T) {
			home := t.TempDir()
			env := commandHostCLIEnv(t, home)
			tc.payload = strings.ReplaceAll(tc.payload, "/home", home)
			sp := tc.settingsPath(home)

			// 1. wire creates the settings file with agent-hud's render command.
			code, out, errStr := runCLI(t, env, "", "wire", "--host", tc.host)
			if code != 0 || !strings.Contains(out, "wired "+tc.host) {
				t.Fatalf("wire --host %s: code=%d out=%q err=%q", tc.host, code, out, errStr)
			}
			raw, err := os.ReadFile(sp)
			if err != nil {
				t.Fatalf("wire did not create %s: %v", sp, err)
			}
			if !strings.Contains(string(raw), "render --host "+tc.host) {
				t.Fatalf("wired %s lacks render command:\n%s", tc.host, raw)
			}

			// 2. doctor --host <id> --json reports Detected=true Wired=true.
			code, out, errStr = runCLI(t, env, "", "doctor", "--host", tc.host, "--json")
			if code != 0 {
				t.Fatalf("doctor --host %s: code=%d err=%q out=%s", tc.host, code, errStr, out)
			}
			var rep port.DoctorReport
			if err := json.Unmarshal([]byte(out), &rep); err != nil {
				t.Fatalf("doctor json: %v (%s)", err, out)
			}
			if !rep.OK || !rep.SmokeRenderOK || len(rep.Hosts) != 1 || !rep.Hosts[0].Detected || !rep.Hosts[0].Wired || rep.Hosts[0].ForeignOwner {
				t.Fatalf("doctor after wire = %+v", rep)
			}

			// 3. render --host <id> turns the host's real payload into an ANSI status line within budget.
			for _, width := range []string{"120", "60"} {
				code, out, errStr = runCLI(t, env, tc.payload, "render", "--host", tc.host, "--format", "ansi", "--width", width)
				if code != 0 {
					t.Fatalf("render --host %s: code=%d err=%q", tc.host, code, errStr)
				}
				if !strings.Contains(out, "\x1b[") {
					t.Fatalf("render --host %s produced no ANSI output: %q", tc.host, out)
				}
				plain := piAnsiRe.ReplaceAllString(out, "")
				if !strings.Contains(plain, tc.renderMustContain) {
					t.Fatalf("render --host %s lost model %q:\n%q", tc.host, tc.renderMustContain, plain)
				}
				limit := 120
				if width == "60" {
					limit = 60
				}
				for i, line := range strings.Split(strings.TrimRight(plain, "\n"), "\n") {
					if w := uniseg.StringWidth(line); w > limit {
						t.Fatalf("render --host %s line %d width %d > %d: %q", tc.host, i, w, limit, line)
					}
				}
			}

			// 4. preview --host <id> renders the built-in sample without any host installed.
			code, out, errStr = runCLI(t, env, "", "preview", "--host", tc.host, "--width", "80")
			if code != 0 || !strings.Contains(out, "\x1b[") {
				t.Fatalf("preview --host %s: code=%d err=%q", tc.host, code, errStr)
			}
			for i, line := range strings.Split(strings.TrimRight(piAnsiRe.ReplaceAllString(out, ""), "\n"), "\n") {
				if w := uniseg.StringWidth(line); w > 80 {
					t.Fatalf("preview --host %s line %d width %d > 80: %q", tc.host, i, w, line)
				}
			}

			// 5. unwire removes agent-hud's entry and doctor agrees.
			code, out, errStr = runCLI(t, env, "", "unwire", "--host", tc.host)
			if code != 0 || !strings.Contains(out, "unwired "+tc.host) {
				t.Fatalf("unwire --host %s: code=%d out=%q err=%q", tc.host, code, out, errStr)
			}
			raw, _ = os.ReadFile(sp)
			if strings.Contains(string(raw), "agent-hud") {
				t.Fatalf("unwired %s still references agent-hud:\n%s", tc.host, raw)
			}
			code, out, _ = runCLI(t, env, "", "doctor", "--host", tc.host, "--json")
			var after port.DoctorReport
			if code != 0 || json.Unmarshal([]byte(out), &after) != nil {
				t.Fatalf("doctor after unwire: code=%d out=%s", code, out)
			}
			if len(after.Hosts) != 1 || after.Hosts[0].Wired || after.Hosts[0].ForeignOwner {
				t.Fatalf("doctor after unwire = %+v", after)
			}
		})
	}
}

// TestCLICommandHostsForeignStatusLineProtection verifies the exit-3 contract and byte-exact
// restore through the CLI for every new host.
func TestCLICommandHostsForeignStatusLineProtection(t *testing.T) {
	for _, tc := range commandHostCases("/home") {
		t.Run(tc.host, func(t *testing.T) {
			home := t.TempDir()
			env := commandHostCLIEnv(t, home)
			sp := tc.settingsPath(home)
			if err := os.MkdirAll(filepath.Dir(sp), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(sp, []byte(tc.foreignDoc), 0o600); err != nil {
				t.Fatal(err)
			}

			// Refuse without --replace: exit 3, file untouched.
			code, _, errStr := runCLI(t, env, "", "wire", "--host", tc.host)
			if code != 3 {
				t.Fatalf("wire over foreign %s: code=%d want 3 (err=%q)", tc.host, code, errStr)
			}
			if got := readCLISettings(t, sp); got != tc.foreignDoc {
				t.Fatalf("refused wire mutated %s settings", tc.host)
			}
			// doctor reports the foreign owner instead of "wired".
			code, out, _ := runCLI(t, env, "", "doctor", "--host", tc.host, "--json")
			var rep port.DoctorReport
			if code != 0 || json.Unmarshal([]byte(out), &rep) != nil {
				t.Fatalf("doctor foreign: code=%d out=%s", code, out)
			}
			if len(rep.Hosts) != 1 || !rep.Hosts[0].ForeignOwner || rep.Hosts[0].Wired || rep.Hosts[0].Command != tc.foreignCmd {
				t.Fatalf("doctor foreign status = %+v want ForeignOwner cmd=%q", rep.Hosts, tc.foreignCmd)
			}
			// unwire also refuses on a foreign owner.
			if code, _, _ = runCLI(t, env, "", "unwire", "--host", tc.host); code != 3 {
				t.Fatalf("unwire over foreign %s: code=%d want 3", tc.host, code)
			}

			// --replace backs up and swaps the command.
			code, out, errStr = runCLI(t, env, "", "wire", "--host", tc.host, "--replace")
			if code != 0 {
				t.Fatalf("wire --replace %s: code=%d err=%q", tc.host, code, errStr)
			}
			wired := readCLISettings(t, sp)
			if !strings.Contains(wired, "render --host "+tc.host) {
				t.Fatalf("wire --replace %s did not install command:\n%s", tc.host, wired)
			}
			// unwire restores the original document byte-for-byte (comments included).
			code, out, errStr = runCLI(t, env, "", "unwire", "--host", tc.host)
			if code != 0 || !strings.Contains(out, "restored previous statusLine") {
				t.Fatalf("unwire restore %s: code=%d out=%q err=%q", tc.host, code, out, errStr)
			}
			if got := readCLISettings(t, sp); got != tc.foreignDoc {
				t.Fatalf("restored %s differs:\n got: %q\nwant: %q", tc.host, got, tc.foreignDoc)
			}
		})
	}
}

// TestCLIRejectsUnknownHostAcrossSubcommands ensures every interactive subcommand validates
// --host against the same list, while `render` keeps its hard contract (always exit 0, never
// write diagnostics to stdout) because hosts invoke it on every status refresh.
func TestCLIRejectsUnknownHostAcrossSubcommands(t *testing.T) {
	home := t.TempDir()
	env := commandHostCLIEnv(t, home)
	for _, args := range [][]string{
		{"wire", "--host", "deepseek"},
		{"unwire", "--host", "deepseek"},
		{"doctor", "--host", "deepseek"},
		{"preview", "--host", "deepseek"},
	} {
		code, out, errStr := runCLI(t, env, `{}`, args...)
		if code == 0 {
			t.Errorf("%v: exit 0 for unknown host, want non-zero (stdout=%q)", args, out)
		}
		if !strings.Contains(errStr, "deepseek") {
			t.Errorf("%v: error should name the rejected host, got %q", args, errStr)
		}
	}
	// render: must not crash or leak an error onto stdout for an unknown host.
	code, out, _ := runCLI(t, env, `{"model":{"display_name":"X"}}`, "render", "--host", "deepseek", "--format", "ansi")
	if code != 0 {
		t.Fatalf("render unknown host exit = %d, want 0 (status lines must never fail)", code)
	}
	if strings.Contains(out, "invalid host") || strings.Contains(out, "expected") {
		t.Fatalf("render leaked a diagnostic onto stdout: %q", out)
	}
}

// TestCLIRenderHostFlagSpellingsReachTheNormalizer guards the render fast path against a drift
// between the spellings the flag package accepts and the ones the host-flag pre-scan recognises.
// A missed spelling used to build a claude-only normalizer map, so the host's stdin was discarded
// and every new host rendered a generic `model:--` line with exit code 0.
func TestCLIRenderHostFlagSpellingsReachTheNormalizer(t *testing.T) {
	home := t.TempDir()
	env := commandHostCLIEnv(t, home)
	// One payload per host, each carrying a model name the other hosts would not surface.
	payloads := map[string]string{
		"kimi":    `{"model":"kimi-k2-thinking","gitBranch":"main","contextUsage":0.42,"contextTokens":110000,"maxContextTokens":262144}`,
		"qwen":    `{"model":{"display_name":"Qwen3-Coder","id":"qwen3-coder"},"context_window":{"context_window_size":262144,"used_percentage":12.5}}`,
		"cursor":  `{"model":{"display_name":"Sonnet 4.5","id":"claude-sonnet-4-5"},"render_width_chars":100,"context_window":{"context_window_size":200000,"used_percentage":33}}`,
		"grok":    `{"model":{"id":"grok-4","display_name":"Grok 4.20"},"context_window":{"context_window_size":256000,"used_percentage":7},"trigger":"state"}`,
		"copilot": `{"model":{"display_name":"Claude Sonnet 4.5","id":"claude-sonnet-4-5"},"context_window":{"context_window_size":200000,"used_percentage":21.4}}`,
	}
	mustContain := map[string]string{
		"kimi": "kimi-k2-thinking", "qwen": "Qwen3-Coder", "cursor": "Sonnet 4.5",
		"grok": "Grok 4.20", "copilot": "Claude Sonnet 4.5",
	}
	for host, payload := range payloads {
		for _, args := range [][]string{
			{"--host", host},
			{"--host=" + host},
			{"-host", host},
			{"-host=" + host},
			{"--host", strings.ToUpper(host)},
		} {
			renderArgs := append([]string{"render"}, args...)
			renderArgs = append(renderArgs, "--format", "ansi")
			code, out, errStr := runCLI(t, env, payload, renderArgs...)
			if code != 0 {
				t.Fatalf("%s %v: exit %d err=%q", host, args, code, errStr)
			}
			plain := piAnsiRe.ReplaceAllString(out, "")
			if !strings.Contains(plain, mustContain[host]) {
				t.Fatalf("%s %v: payload ignored, rendered %q", host, args, strings.TrimSpace(plain))
			}
		}
	}
}

// TestCLIGrokNeverEmitsZeroBytes pins the README's promise for Grok Build ("render --host grok
// always emits at least one line, including for an empty or malformed payload"). Grok removes the
// status row when its command prints nothing, so an empty render would unmount the HUD. The test
// drives the real CLI with a layout whose only row is [git], which collapses to zero segments
// outside a repository, and checks that every other host keeps its (empty) behaviour unchanged.
func TestCLIGrokNeverEmitsZeroBytes(t *testing.T) {
	home := t.TempDir()
	env := commandHostCLIEnv(t, home)
	if code, out, errStr := runCLI(t, env, "", "config", "set", `layout.rows=[["git"]]`); code != 0 {
		t.Fatalf("config set layout: code=%d out=%q err=%q", code, out, errStr)
	}

	payloads := []struct {
		name  string
		stdin string
	}{
		{"empty stdin", ""},
		{"malformed json", `{"cwd":"cut`},
		{"json without git state", `{"cwd":"/tmp"}`},
	}
	for _, p := range payloads {
		for _, format := range []string{"ansi", "uitree"} {
			code, out, errStr := runCLI(t, env, p.stdin, "render", "--host", "grok", "--format", format)
			if code != 0 {
				t.Fatalf("grok/%s/%s: exit %d err=%q", format, p.name, code, errStr)
			}
			if strings.TrimSpace(out) == "" {
				t.Fatalf("grok/%s/%s must emit at least one line, got %q", format, p.name, out)
			}
			if n := strings.Count(strings.TrimRight(out, "\n"), "\n") + 1; n != 1 {
				t.Fatalf("grok/%s/%s fallback must be a single line, got %d: %q", format, p.name, n, out)
			}
		}
	}

	// The fallback must carry real content from the payload when there is any.
	code, out, _ := runCLI(t, env, `{"model":{"id":"grok-4","display_name":"Grok 4.20"},"context_window":{"context_window_size":256000,"used_percentage":7}}`, "render", "--host", "grok", "--format", "ansi")
	if code != 0 {
		t.Fatalf("grok render: exit %d", code)
	}
	plain := piAnsiRe.ReplaceAllString(out, "")
	if !strings.Contains(plain, "Grok 4.20") || !strings.Contains(plain, "7%") {
		t.Fatalf("grok fallback lost payload content: %q", plain)
	}

	// A layout that renders fine is left alone: [git] with a branch is exactly one line of branch.
	code, out, _ = runCLI(t, env, `{"workspace":{"current_dir":"/tmp","branch":"main"}}`, "render", "--host", "grok", "--format", "ansi")
	if code != 0 {
		t.Fatalf("grok render with branch: exit %d", code)
	}
	if plain := piAnsiRe.ReplaceAllString(out, ""); !strings.Contains(plain, "main") || strings.Contains(plain, "ctx") {
		t.Fatalf("non-empty [git] layout must not be replaced by the fallback row: %q", plain)
	}

	// Every other host keeps rendering nothing for a collapsed layout (no behaviour change).
	for _, host := range []string{"claude", "kimi", "qwen", "cursor", "copilot"} {
		code, out, _ := runCLI(t, env, "", "render", "--host", host, "--format", "ansi")
		if code != 0 {
			t.Fatalf("%s render: exit %d", host, code)
		}
		if strings.TrimSpace(out) != "" {
			t.Fatalf("%s must keep empty output for a collapsed layout, got %q", host, out)
		}
	}
}

// TestCLIWireKimiAdvisesSingleRowLayout: Kimi Code renders only the first stdout line of the status
// command, so wiring it must surface that fact and the one-line override. The hint goes to stderr so
// stdout stays a single machine-readable "wired ..." line.
func TestCLIWireKimiAdvisesSingleRowLayout(t *testing.T) {
	home := t.TempDir()
	env := commandHostCLIEnv(t, home)

	code, out, errStr := runCLI(t, env, "", "wire", "--host", "kimi")
	if code != 0 {
		t.Fatalf("wire kimi: code=%d err=%q", code, errStr)
	}
	if strings.Count(strings.TrimSpace(out), "\n") != 0 || !strings.Contains(out, "wired kimi") {
		t.Fatalf("stdout must stay a single 'wired kimi' line, got %q", out)
	}
	if !strings.Contains(errStr, "hostOverrides.kimi.preset=minimal") || !strings.Contains(errStr, "Kimi") {
		t.Fatalf("stderr must carry the first-line hint with the override command, got %q", errStr)
	}

	// The hint is kimi-specific: no other host gets it (they render every row).
	for _, host := range []string{"qwen", "cursor", "grok", "copilot"} {
		h := t.TempDir()
		e := commandHostCLIEnv(t, h)
		code, _, errStr := runCLI(t, e, "", "wire", "--host", host)
		if code != 0 {
			t.Fatalf("wire %s: code=%d err=%q", host, code, errStr)
		}
		if strings.Contains(errStr, "hostOverrides.kimi") {
			t.Fatalf("wire %s must not print the kimi hint, got %q", host, errStr)
		}
	}

	// And it is localised: the zh-CN catalog carries the same key.
	h := t.TempDir()
	e := commandHostCLIEnv(t, h)
	e["AGENT_HUD_LOCALE"] = "zh-CN"
	code, _, errStr = runCLI(t, e, "", "wire", "--host", "kimi")
	if code != 0 {
		t.Fatalf("wire kimi zh-CN: code=%d err=%q", code, errStr)
	}
	if !strings.Contains(errStr, "第一行") {
		t.Fatalf("zh-CN hint not used, got %q", errStr)
	}
}
