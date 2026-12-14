package cli_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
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

// payloadWithDir gives the case's payload with its working directory set to dir. The table spells
// the directory as JSON: a path may hold backslashes (Windows), which a JSON string has to escape.
func (c commandHostCase) payloadWithDir(dir string) string {
	quoted, _ := json.Marshal(dir)
	return strings.ReplaceAll(c.payload, "/home", string(quoted[1:len(quoted)-1]))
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

// backupsDir is the directory under home where agent-hud keeps the settings backups of a wire
// --replace. The file names carry the host AND a key of the settings file they belong to, so tests
// look the files up by host prefix instead of rebuilding the name.
func backupsDir(home string) string {
	return filepath.Join(home, "data", "agent-hud", "backups")
}

// hostBackupFiles lists the backup files of host under home (one per settings file), or fails when
// there is none. Backups of other hosts and files that are not backups are left out.
func hostBackupFiles(t *testing.T, home, host string) []string {
	t.Helper()
	ents, err := os.ReadDir(backupsDir(home))
	if err != nil {
		t.Fatalf("backups directory: %v", err)
	}
	var found []string
	for _, e := range ents {
		if !e.IsDir() && strings.HasPrefix(e.Name(), host+"-statusline") {
			found = append(found, filepath.Join(backupsDir(home), e.Name()))
		}
	}
	if len(found) == 0 {
		t.Fatalf("no backup for %s under %s", host, backupsDir(home))
	}
	return found
}

// noBackups reports whether the backups directory holds no file at all.
func noBackups(t *testing.T, home string) bool {
	t.Helper()
	ents, err := os.ReadDir(backupsDir(home))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return true
		}
		t.Fatalf("backups directory: %v", err)
	}
	for _, e := range ents {
		if !e.IsDir() {
			return false
		}
	}
	return true
}

// TestCLICommandHostsEndToEnd drives every new command host through the real CLI surface:
// wire -> doctor -> render -> unwire, plus the foreign-statusLine protection contract (exit 3,
// byte-identical refusal, --replace backup, byte-exact restore).
func TestCLICommandHostsEndToEnd(t *testing.T) {
	for _, tc := range commandHostCases("/home") {
		t.Run(tc.host, func(t *testing.T) {
			home := t.TempDir()
			env := commandHostCLIEnv(t, home)
			payload := tc.payloadWithDir(home)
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
				code, out, errStr = runCLI(t, env, payload, "render", "--host", tc.host, "--format", "ansi", "--width", width)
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
			code, _, errStr = runCLI(t, env, "", "wire", "--host", tc.host, "--replace")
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
// between the spellings the flag package accepts and the ones the host-flag pre-scan recognizes.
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
// outside a repository, and checks that every other host keeps its (empty) behavior unchanged.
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

	// Every other host keeps rendering nothing for a collapsed layout (no behavior change).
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

	// And it is localized: the zh-CN catalog carries the same key.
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

// TestCLICommandHostArrayOfTablesIsRefusedCleanly replays finding #2 through the real CLI. When the
// status line is an array of tables ([[status_line]] / [[ui.status_line]]), `unwire --host kimi`
// used to exit 0 and delete the user's command, and `wire --host kimi` failed with an
// "internal error". Both must now refuse without touching the file, and doctor must not call the
// shape wired.
func TestCLICommandHostArrayOfTablesIsRefusedCleanly(t *testing.T) {
	foreign := "/usr/local/bin/other-hud"
	cases := []struct {
		host   string
		before string
	}{
		{"kimi", "[[status_line]]\ncommand = \"" + foreign + "\"\n"},
		{"grok", "[[ui.status_line]]\ntype = \"command\"\ncommand = \"" + foreign + " --grok\"\n"},
	}
	for _, tc := range cases {
		t.Run(tc.host, func(t *testing.T) {
			home := t.TempDir()
			env := commandHostCLIEnv(t, home)
			sp := commandHostPathForCLI(t, home, tc.host)
			if err := os.MkdirAll(filepath.Dir(sp), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(sp, []byte(tc.before), 0o600); err != nil {
				t.Fatal(err)
			}

			// unwire: non-zero exit, a clear (non-internal) explanation, file byte-identical.
			code, out, errStr := runCLI(t, env, "", "unwire", "--host", tc.host)
			if code == 0 || strings.Contains(out, "unwired") {
				t.Fatalf("unwire on [[...]] %s: code=%d out=%q, want a refusal", tc.host, code, out)
			}
			assertUnsupportedShapeError(t, "unwire", tc.host, code, errStr)
			if got := readCLISettings(t, sp); got != tc.before {
				t.Fatalf("unwire deleted a command inside an array element:\n got: %q\nwant: %q", got, tc.before)
			}

			// wire without --replace: the element's third-party command does NOT get the exit-3
			// "re-run with --replace" treatment, because --replace cannot edit an array element;
			// the accurate unsupported-shape refusal is used instead.
			code, out, errStr = runCLI(t, env, "", "wire", "--host", tc.host)
			if code == 0 || strings.Contains(out, "wired") {
				t.Fatalf("wire on [[...]] %s: code=%d out=%q, want a refusal", tc.host, code, out)
			}
			assertUnsupportedShapeError(t, "wire", tc.host, code, errStr)
			if got := readCLISettings(t, sp); got != tc.before {
				t.Fatalf("refused wire mutated %s settings", tc.host)
			}

			// wire --replace: must refuse the unsupported shape instead of failing an internal
			// invariant ("Key 'status_line' has already been defined").
			code, out, errStr = runCLI(t, env, "", "wire", "--host", tc.host, "--replace")
			if code == 0 || strings.Contains(out, "wired") {
				t.Fatalf("wire --replace on [[...]] %s: code=%d out=%q, want a refusal", tc.host, code, out)
			}
			assertUnsupportedShapeError(t, "wire --replace", tc.host, code, errStr)
			if got := readCLISettings(t, sp); got != tc.before {
				t.Fatalf("wire --replace mutated %s settings", tc.host)
			}
			if !noBackups(t, home) {
				t.Fatalf("refused wire --replace must not leave a backup behind")
			}

			// doctor: never "wired"; the third-party element command is reported as the owner.
			code, out, _ = runCLI(t, env, "", "doctor", "--host", tc.host, "--json")
			var rep port.DoctorReport
			if code != 0 || json.Unmarshal([]byte(out), &rep) != nil {
				t.Fatalf("doctor [[...]] %s: code=%d out=%s", tc.host, code, out)
			}
			if len(rep.Hosts) != 1 || rep.Hosts[0].Wired || !rep.Hosts[0].ForeignOwner {
				t.Fatalf("doctor on [[...]] %s = %+v, want Wired=false ForeignOwner=true", tc.host, rep.Hosts)
			}
			if !strings.Contains(strings.ToLower(rep.Hosts[0].StatusMessage), "array") {
				t.Fatalf("doctor should explain the unsupported array shape, got %q", rep.Hosts[0].StatusMessage)
			}
		})
	}
}

// commandHostPathForCLI returns the settings path the CLI resolves for the two TOML command hosts.
func commandHostPathForCLI(t *testing.T, home, host string) string {
	t.Helper()
	switch host {
	case "kimi":
		return filepath.Join(home, ".kimi-code", "tui.toml")
	case "grok":
		return filepath.Join(home, ".grok", "config.toml")
	}
	t.Fatalf("no settings path registered for %q", host)
	return ""
}

// assertUnsupportedShapeError checks that a refused command exits non-zero with a message that
// names the array shape and is not an internal-error leak. Exit 3 is rejected on purpose: it is
// reserved for ErrForeignStatusLine, whose "--replace" advice cannot work for an array element.
func assertUnsupportedShapeError(t *testing.T, what, host string, code int, errStr string) {
	t.Helper()
	if code == 0 {
		t.Fatalf("%s %s: exit 0, want a refusal", what, host)
	}
	if code == 3 {
		t.Fatalf("%s %s: exit 3 is reserved for a replaceable foreign statusLine, got %q", what, host, errStr)
	}
	if strings.Contains(errStr, "internal error") {
		t.Fatalf("%s %s must not leak an internal error: %q", what, host, errStr)
	}
	if !strings.Contains(strings.ToLower(errStr), "array of tables") || !strings.Contains(errStr, host) {
		t.Fatalf("%s %s should explain the unsupported array shape for the host, got %q", what, host, errStr)
	}
}

// TestCLICommandHostUnwireWithoutOwnEntryIsNoop replays the stale-backup repro through the real CLI
// for every command host. After `wire --replace`, the settings file is rewritten without agent-hud's
// command. unwire used to "restore" the long-gone third-party status line into that new file (appending
// [status_line] to a kimi/grok TOML file, re-marshalling a JSON file agent-hud was no longer part of).
// It must now be a no-op: exit 0, no "restored" message, byte-identical file, backup kept.
func TestCLICommandHostUnwireWithoutOwnEntryIsNoop(t *testing.T) {
	withoutStatusLine := map[string]string{
		"kimi":    "[ui]\ntheme = \"dark\"\n",
		"qwen":    "{\n  \"theme\": \"dark\"\n}\n",
		"cursor":  "{\n  \"version\": 1\n}\n",
		"grok":    "[ui]\ntheme = \"dark\"\n",
		"copilot": "// Copilot CLI settings\n{\n  \"enableAutoUpdate\": true\n}\n",
	}
	for _, tc := range commandHostCases("/home") {
		for _, state := range []string{"replaced-without-statusline", "blank", "deleted"} {
			t.Run(tc.host+"/"+state, func(t *testing.T) {
				home := t.TempDir()
				env := commandHostCLIEnv(t, home)
				sp := tc.settingsPath(home)
				if err := os.MkdirAll(filepath.Dir(sp), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(sp, []byte(tc.foreignDoc), 0o600); err != nil {
					t.Fatal(err)
				}

				if code, _, errStr := runCLI(t, env, "", "wire", "--host", tc.host, "--replace"); code != 0 {
					t.Fatalf("wire --replace: code=%d err=%q", code, errStr)
				}
				files := hostBackupFiles(t, home, tc.host)
				if len(files) != 1 {
					t.Fatalf("wire --replace must leave exactly one backup for %s, got %v", tc.host, files)
				}
				bp := files[0]

				// The settings file loses agent-hud's command behind agent-hud's back.
				want := withoutStatusLine[tc.host]
				switch state {
				case "replaced-without-statusline":
					if err := os.WriteFile(sp, []byte(want), 0o600); err != nil {
						t.Fatal(err)
					}
				case "blank":
					if err := os.WriteFile(sp, nil, 0o600); err != nil {
						t.Fatal(err)
					}
					want = ""
				case "deleted":
					if err := os.Remove(sp); err != nil {
						t.Fatal(err)
					}
					want = ""
				}

				code, out, errStr := runCLI(t, env, "", "unwire", "--host", tc.host)
				if code != 0 {
					t.Fatalf("unwire without our entry: code=%d out=%q err=%q", code, out, errStr)
				}
				if strings.Contains(out, "restored") {
					t.Fatalf("unwire claimed a restore of a status line agent-hud is not part of: %q", out)
				}
				if !strings.Contains(out, "unwired "+tc.host) {
					t.Fatalf("unwire output = %q, want a plain \"unwired <host>\" line", out)
				}
				if state == "deleted" {
					if _, err := os.Stat(sp); !errors.Is(err, os.ErrNotExist) {
						t.Fatalf("unwire recreated the deleted settings file (err=%v)", err)
					}
				} else if got := readCLISettings(t, sp); got != want {
					t.Fatalf("unwire changed %s settings it is no longer part of:\n got: %q\nwant: %q", tc.host, got, want)
				}
				if _, err := os.Stat(bp); err != nil {
					t.Fatalf("backup must survive a no-op unwire: %v", err)
				}

				// doctor agrees: not wired, no command, and the backup is still reported.
				code, out, _ = runCLI(t, env, "", "doctor", "--host", tc.host, "--json")
				var rep port.DoctorReport
				if code != 0 || json.Unmarshal([]byte(out), &rep) != nil {
					t.Fatalf("doctor: code=%d out=%s", code, out)
				}
				if len(rep.Hosts) != 1 || rep.Hosts[0].Wired || rep.Hosts[0].ForeignOwner || rep.Hosts[0].Command != "" {
					t.Fatalf("doctor after no-op unwire = %+v", rep.Hosts)
				}
				if !strings.Contains(rep.Hosts[0].StatusMessage, "not wired") {
					t.Fatalf("doctor status message = %q, want not wired", rep.Hosts[0].StatusMessage)
				}
			})
		}
	}
}

// TestCLIUnwireSurvivesUnusableBackup pins the CLI contract for "a backup must never block unwire":
// when the backup on disk cannot be restored for this host, `unwire` still exits 0 and removes
// agent-hud's entry, does NOT claim a restore, and says on stderr what happened to the backup.
func TestCLIUnwireSurvivesUnusableBackup(t *testing.T) {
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
			if code, _, errStr := runCLI(t, env, "", "wire", "--host", tc.host, "--replace"); code != 0 {
				t.Fatalf("wire --replace %s: code=%d err=%q", tc.host, code, errStr)
			}

			// A kimi TOML backup copied under any other host's name is unusable everywhere except
			// kimi/grok; for those two a truncated JSON payload plays the same broken-backup role.
			payload := "[status_line]\ncommand = \"/x\"\n"
			if tc.host == "kimi" || tc.host == "grok" {
				payload = `{"ui":{"statusLine":{"type":"com`
			}
			files := hostBackupFiles(t, home, tc.host)
			if len(files) != 1 {
				t.Fatalf("wire --replace must leave exactly one backup for %s, got %v", tc.host, files)
			}
			backupPath := files[0]
			backupJSON, err := json.Marshal(map[string]any{
				"backedUpAt":  "2026-01-01T00:00:00Z",
				"hadPrevious": true,
				"host":        tc.host,
				"previousB64": base64.StdEncoding.EncodeToString([]byte(payload)),
				"previousCmd": "/x",
			})
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(backupPath, append(backupJSON, '\n'), 0o600); err != nil {
				t.Fatal(err)
			}

			code, out, errStr := runCLI(t, env, "", "unwire", "--host", tc.host)
			if code != 0 {
				t.Fatalf("unwire with unusable %s backup: code=%d want 0 (bricked) out=%q err=%q", tc.host, code, out, errStr)
			}
			if !strings.Contains(out, "unwired "+tc.host) || strings.Contains(out, "restored previous statusLine") {
				t.Fatalf("stdout must report a plain unwire, got %q", out)
			}
			if !strings.Contains(errStr, "could not be restored") || !strings.Contains(errStr, backupPath+".corrupt") {
				t.Fatalf("stderr must warn that the backup was skipped and where it was kept, got %q", errStr)
			}
			if got := readCLISettings(t, sp); strings.Contains(got, "agent-hud") {
				t.Fatalf("unwire left agent-hud wired in %s:\n%s", tc.host, got)
			}
			// Retrying reports the same clean state: unwired, no foreign owner — unless the fallback
			// left the user's own status-line choice behind. For kimi it does: the fallback deletes
			// agent-hud's keys only, so `[status_line]` keeps the `items` the user configured, an
			// existing status line without a command, which doctor reports as the existing choice and
			// a second unwire refuses over (exit 3) rather than deleting the user's setting.
			code, out, _ = runCLI(t, env, "", "doctor", "--host", tc.host, "--json")
			var rep port.DoctorReport
			if code != 0 || json.Unmarshal([]byte(out), &rep) != nil {
				t.Fatalf("doctor after unwire: code=%d out=%s", code, out)
			}
			if len(rep.Hosts) != 1 || rep.Hosts[0].Wired {
				t.Fatalf("doctor after fallback unwire = %+v", rep)
			}
			if tc.host == "kimi" {
				if !rep.Hosts[0].ForeignOwner {
					t.Fatalf("doctor must report the status line the fallback left behind for kimi: %+v", rep)
				}
				if code, _, _ := runCLI(t, env, "", "unwire", "--host", tc.host); code != 3 {
					t.Fatalf("second unwire over the kimi status line the fallback left behind: code=%d want 3", code)
				}
				if got := readCLISettings(t, sp); strings.Contains(got, "agent-hud") || !strings.Contains(got, "items") {
					t.Fatalf("the refused second unwire changed kimi:\n%s", got)
				}
				return
			}
			if rep.Hosts[0].ForeignOwner {
				t.Fatalf("doctor after fallback unwire = %+v, want no foreign owner", rep)
			}
		})
	}
}

// TestCLICommandHostBareAgentHUDArgumentIsForeign replays review finding P1-C through the real
// CLI: a third-party status line whose command carries "agent-hud" as a bare argument
// (my-status --label agent-hud) or as a quoted label (echo "agent-hud" | my-status) used to read
// as agent-hud's own because the word was delimited by whitespace or a quote. doctor said "wired",
// `wire` overwrote the line without the exit-3 conflict and without a backup, and `unwire`
// deleted it (Copilot's settings.json became {}). The line must get the full third-party
// contract: exit 3 with a byte-identical file for wire and unwire, "foreign" from doctor, a backup
// from wire --replace, and a byte-exact restore from unwire.
func TestCLICommandHostBareAgentHUDArgumentIsForeign(t *testing.T) {
	q := func(s string) string { b, _ := json.Marshal(s); return string(b) }
	const bare = "my-status --label agent-hud"
	const quoted = `echo "agent-hud" | my-status`
	cases := []struct {
		host   string
		before string
		cmd    string
	}{
		{"copilot", "{\"statusLine\":{\"type\":\"command\",\"command\":" + q(bare) + "},\"enableAutoUpdate\":true}\n", bare},
		{"copilot", "// Copilot CLI settings\n{\n  \"statusLine\": { \"type\": \"command\", \"command\": " + q(quoted) + " },\n  \"enableAutoUpdate\": true\n}\n", quoted},
		{"qwen", "{\n  \"theme\": \"dark\",\n  \"ui\": {\n    \"statusLine\": { \"type\": \"command\", \"command\": " + q(bare) + " },\n    \"showTips\": false\n  }\n}\n", bare},
		{"qwen", "{\n  \"ui\": { \"statusLine\": { \"type\": \"command\", \"command\": " + q(quoted) + " } }\n}\n", quoted},
	}
	for _, tc := range cases {
		name := tc.host + "/bare-argument"
		if tc.cmd == quoted {
			name = tc.host + "/quoted-label"
		}
		t.Run(name, func(t *testing.T) {
			home := t.TempDir()
			env := commandHostCLIEnv(t, home)
			var sp string
			for _, c := range commandHostCases("/home") {
				if c.host == tc.host {
					sp = c.settingsPath(home)
				}
			}
			if sp == "" {
				t.Fatalf("no settings path registered for %q", tc.host)
			}
			if err := os.MkdirAll(filepath.Dir(sp), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(sp, []byte(tc.before), 0o600); err != nil {
				t.Fatal(err)
			}

			// doctor names the third party instead of "wired".
			code, out, _ := runCLI(t, env, "", "doctor", "--host", tc.host, "--json")
			var rep port.DoctorReport
			if code != 0 || json.Unmarshal([]byte(out), &rep) != nil {
				t.Fatalf("doctor: code=%d out=%s", code, out)
			}
			if len(rep.Hosts) != 1 || !rep.Hosts[0].ForeignOwner || rep.Hosts[0].Wired || rep.Hosts[0].Command != tc.cmd {
				t.Fatalf("doctor = %+v, want ForeignOwner=true, Wired=false, Command=%q", rep.Hosts, tc.cmd)
			}
			// The default bind refuses with exit 3 and leaves the file alone, with no backup.
			if code, _, errStr := runCLI(t, env, "", "wire", "--host", tc.host); code != 3 {
				t.Fatalf("wire over a bare-argument line: code=%d want 3 (err=%q)", code, errStr)
			}
			if got := readCLISettings(t, sp); got != tc.before {
				t.Fatalf("refused wire mutated %s settings", tc.host)
			}
			if !noBackups(t, home) {
				t.Fatalf("a refused wire left a backup behind")
			}
			// So does the unbind.
			if code, _, errStr := runCLI(t, env, "", "unwire", "--host", tc.host); code != 3 {
				t.Fatalf("unwire over a bare-argument line: code=%d want 3 (err=%q)", code, errStr)
			}
			if got := readCLISettings(t, sp); got != tc.before {
				t.Fatalf("refused unwire mutated %s settings", tc.host)
			}
			// --replace backs the third party's line up and swaps in agent-hud's.
			if code, _, errStr := runCLI(t, env, "", "wire", "--host", tc.host, "--replace"); code != 0 {
				t.Fatalf("wire --replace: code=%d err=%q", code, errStr)
			}
			if files := hostBackupFiles(t, home, tc.host); len(files) != 1 {
				t.Fatalf("wire --replace must leave exactly one backup, got %v", files)
			}
			if wired := readCLISettings(t, sp); !strings.Contains(wired, "render --host "+tc.host) {
				t.Fatalf("wire --replace did not install the command:\n%s", wired)
			}
			// unwire restores the third party's line byte-for-byte, comments included.
			code, out, errStr := runCLI(t, env, "", "unwire", "--host", tc.host)
			if code != 0 || !strings.Contains(out, "restored previous statusLine") {
				t.Fatalf("unwire restore: code=%d out=%q err=%q", code, out, errStr)
			}
			if got := readCLISettings(t, sp); got != tc.before {
				t.Fatalf("restored %s differs:\n got: %q\nwant: %q", tc.host, got, tc.before)
			}
		})
	}
}
