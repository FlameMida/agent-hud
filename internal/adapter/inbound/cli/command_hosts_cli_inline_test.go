package cli_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/FlameMida/agent-hud/internal/port"
)

// assertInlineTableRefusalCLI checks a refused command: it exits non-zero with a message that
// names the inline-table shape for host and is not an internal-error leak. Exit 3 is rejected on
// purpose: it is reserved for ErrForeignStatusLine, whose "--replace" advice cannot work here.
func assertInlineTableRefusalCLI(t *testing.T, what, host string, code int, errStr string) {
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
	if !strings.Contains(errStr, "inline table") || !strings.Contains(errStr, host) {
		t.Fatalf("%s %s should explain the inline-table shape for the host, got %q", what, host, errStr)
	}
}

// TestCLICommandHostInlineTableIsRefusedCleanly is the inline-table counterpart of the array case:
// the status line is nested in a larger inline table (`ui = { status_line = { ... } }`), or is an
// inline table spread over several lines. `unwire` used to exit 0 and "unwire" a file it had not
// touched, `wire` said "internal error", and doctor called the file wired. Every command refuses
// with one explanation and leaves the file byte-identical.
func TestCLICommandHostInlineTableIsRefusedCleanly(t *testing.T) {
	foreign := "/usr/local/bin/other-hud"
	ours := "/data/agent-hud/bin/agent-hud render --host grok"
	cases := []struct {
		host, before, where string
	}{
		{"grok", "# Grok Build config\nui = { theme = \"dark\", status_line = { type = \"command\", command = \"" + foreign + " --grok\" } }\n",
			"inside a larger inline table"},
		{"grok", "# Grok Build config\nui = {\n  theme = \"dark\",\n  status_line = {\n    type = \"command\",\n    command = \"" + foreign + " --grok\"\n  },\n}\n",
			"inside a larger inline table"},
		{"grok", "# Grok Build config\n[ui]\ntheme = \"dark\"\nstatus_line = {\n  type = \"command\",\n  command = \"" + foreign + " --grok\"\n}\n",
			"inline table over several lines"},
		{"kimi", "# Kimi TUI config\nstatus_line = {\n  command = \"" + foreign + " --kimi\"\n}\n\n[ui]\ntheme = \"dark\"\n",
			"inline table over several lines"},
		// agent-hud's own command, copied there by hand: nothing is wired, and the file is not
		// touched either. A silent "unwired" would be a false success.
		{"grok", "ui = { status_line = { type = \"command\", command = \"" + ours + "\" } }\n", "inside a larger inline table"},
	}
	for _, tc := range cases {
		t.Run(tc.host+" "+tc.where+" "+lastWord(t, tc.before), func(t *testing.T) {
			home := t.TempDir()
			env := commandHostCLIEnv(t, home)
			sp := commandHostPathForCLI(t, home, tc.host)
			if err := os.MkdirAll(filepath.Dir(sp), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(sp, []byte(tc.before), 0o600); err != nil {
				t.Fatal(err)
			}

			code, out, errStr := runCLI(t, env, "", "unwire", "--host", tc.host)
			if code == 0 || strings.Contains(out, "unwired") {
				t.Fatalf("unwire on an inline table %s: code=%d out=%q, want a refusal", tc.host, code, out)
			}
			assertInlineTableRefusalCLI(t, "unwire", tc.host, code, errStr)
			if !strings.Contains(errStr, tc.where) {
				t.Fatalf("unwire should say where the status line is written (%q): %q", tc.where, errStr)
			}
			if got := readCLISettings(t, sp); got != tc.before {
				t.Fatalf("unwire changed the settings:\n got: %q\nwant: %q", got, tc.before)
			}

			code, out, errStr = runCLI(t, env, "", "wire", "--host", tc.host)
			if code == 0 || strings.Contains(out, "wired") {
				t.Fatalf("wire on an inline table %s: code=%d out=%q, want a refusal", tc.host, code, out)
			}
			assertInlineTableRefusalCLI(t, "wire", tc.host, code, errStr)
			if got := readCLISettings(t, sp); got != tc.before {
				t.Fatalf("refused wire mutated %s settings", tc.host)
			}

			code, out, errStr = runCLI(t, env, "", "wire", "--host", tc.host, "--replace")
			if code == 0 || strings.Contains(out, "wired") {
				t.Fatalf("wire --replace on an inline table %s: code=%d out=%q, want a refusal", tc.host, code, out)
			}
			assertInlineTableRefusalCLI(t, "wire --replace", tc.host, code, errStr)
			if got := readCLISettings(t, sp); got != tc.before {
				t.Fatalf("wire --replace mutated %s settings", tc.host)
			}
			if _, err := os.Stat(filepath.Join(home, "data", "backups", tc.host+"-statusline.json")); !os.IsNotExist(err) {
				t.Fatalf("refused wire --replace must not leave a backup behind (stat err=%v)", err)
			}

			// doctor: never "wired"; the shape is named.
			code, out, _ = runCLI(t, env, "", "doctor", "--host", tc.host, "--json")
			var rep port.DoctorReport
			if code != 0 || json.Unmarshal([]byte(out), &rep) != nil {
				t.Fatalf("doctor on an inline table %s: code=%d out=%s", tc.host, code, out)
			}
			if len(rep.Hosts) != 1 || rep.Hosts[0].Wired || !strings.Contains(strings.ToLower(rep.Hosts[0].StatusMessage), "inline table") {
				t.Fatalf("doctor = %+v, want Wired=false and the inline-table shape named", rep.Hosts)
			}
			if wantForeign := !strings.Contains(tc.before, "agent-hud"); rep.Hosts[0].ForeignOwner != wantForeign {
				t.Fatalf("doctor ForeignOwner = %v, want %v (%+v)", rep.Hosts[0].ForeignOwner, wantForeign, rep.Hosts[0])
			}
		})
	}
}

// lastWord tells the third-party and agent-hud's own command apart in a subtest name.
func lastWord(t *testing.T, doc string) string {
	t.Helper()
	if strings.Contains(doc, "agent-hud") {
		return "own"
	}
	return "foreign"
}
