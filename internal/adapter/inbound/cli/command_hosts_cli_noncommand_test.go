package cli_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/FlameMida/agent-hud/internal/port"
)

// cliNonCommandDocs is, per command host, a settings document whose status line is configured
// without a command (a user preset, an explicit null, `type = "disabled"`, a table holding only the
// user's keys). Only a non-empty command used to count as an existing status line, so `wire`
// overwrote these without --replace and without a backup, `doctor` said "not wired", and `unwire`
// deleted the user's value. Through the CLI the contract is now the same as for a third-party
// command: exit 3 and a byte-identical file without --replace, `foreignOwner: true` from doctor,
// a backup and a byte-exact restore with --replace.
func TestCLICommandHostProtectsANonCommandStatusLine(t *testing.T) {
	docs := map[string]string{
		"qwen":    "{\n  \"theme\": \"dark\",\n  \"ui\": { \"showTips\": false, \"statusLine\": {\"type\": \"preset\", \"items\": [\"model-with-reasoning\"]} }\n}\n",
		"cursor":  "{\n  \"version\": 1,\n  \"statusLine\": { \"type\": \"preset\", \"items\": [\"model\"] },\n  \"notifications\": { \"enabled\": true }\n}\n",
		"grok":    "# Grok Build\n[ui.status_line]\ntype = \"disabled\"\n\n[ui]\ntheme = \"dark\"\n",
		"copilot": "// Copilot CLI settings\n{\n  // keep this comment\n  \"statusLine\": { \"type\": \"preset\", \"items\": [\"model\"] },\n  \"enableAutoUpdate\": true\n}\n",
		"kimi":    "# Kimi TUI\n[status_line]\nitems = [\"model\"]\n",
	}
	nulls := map[string]string{
		"qwen":    "{\n  \"ui\": { \"showTips\": false, \"statusLine\": null }\n}\n",
		"cursor":  "{\n  \"version\": 1,\n  \"statusLine\": null\n}\n",
		"copilot": "// Copilot CLI settings\n{\n  \"statusLine\": null,\n  \"enableAutoUpdate\": true\n}\n",
	}
	for _, tc := range commandHostCases("/home") {
		for name, doc := range map[string]string{"preset": docs[tc.host], "null": nulls[tc.host]} {
			if doc == "" {
				continue
			}
			t.Run(tc.host+"/"+name, func(t *testing.T) {
				home := t.TempDir()
				env := commandHostCLIEnv(t, home)
				sp := tc.settingsPath(home)
				if err := os.MkdirAll(filepath.Dir(sp), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(sp, []byte(doc), 0o600); err != nil {
					t.Fatal(err)
				}

				// doctor: an existing choice, reported as the foreign owner, not "not wired".
				code, out, _ := runCLI(t, env, "", "doctor", "--host", tc.host, "--json")
				var rep port.DoctorReport
				if code != 0 || json.Unmarshal([]byte(out), &rep) != nil {
					t.Fatalf("doctor: code=%d out=%s", code, out)
				}
				if len(rep.Hosts) != 1 || rep.Hosts[0].Wired || !rep.Hosts[0].ForeignOwner || rep.Hosts[0].Command != "" {
					t.Fatalf("doctor = %+v, want Wired=false ForeignOwner=true Command=\"\"", rep.Hosts)
				}
				if strings.Contains(rep.Hosts[0].StatusMessage, "not wired") {
					t.Fatalf("doctor must not call an existing status line \"not wired\": %q", rep.Hosts[0].StatusMessage)
				}

				// wire without --replace: exit 3, the conflict message, file byte-identical.
				code, out, errStr := runCLI(t, env, "", "wire", "--host", tc.host)
				if code != 3 || strings.Contains(out, "wired") {
					t.Fatalf("wire over an existing status line: code=%d out=%q, want exit 3", code, out)
				}
				if !strings.Contains(errStr, tc.host) || !strings.Contains(errStr, "--replace") {
					t.Fatalf("wire must point at --replace: %q", errStr)
				}
				if got := readCLISettings(t, sp); got != doc {
					t.Fatalf("the refused wire changed %s settings", tc.host)
				}
				if !noBackups(t, home) {
					t.Fatalf("the refused wire left a backup behind")
				}
				// unwire over it: exit 3 as well, nothing touched.
				if code, _, _ = runCLI(t, env, "", "unwire", "--host", tc.host); code != 3 {
					t.Fatalf("unwire over an existing status line: code=%d want 3", code)
				}
				if got := readCLISettings(t, sp); got != doc {
					t.Fatalf("the refused unwire changed %s settings", tc.host)
				}

				// wire --replace: exit 0, a backup under the settings-file-keyed name.
				if code, out, errStr = runCLI(t, env, "", "wire", "--host", tc.host, "--replace"); code != 0 {
					t.Fatalf("wire --replace %s: code=%d err=%q", tc.host, code, errStr)
				}
				if !strings.Contains(out, "wired "+tc.host) {
					t.Fatalf("wire --replace output = %q", out)
				}
				files := hostBackupFiles(t, home, tc.host)
				if len(files) != 1 {
					t.Fatalf("wire --replace must leave exactly one backup for %s, got %v", tc.host, files)
				}
				if wired := readCLISettings(t, sp); !strings.Contains(wired, "render --host "+tc.host) {
					t.Fatalf("wire --replace did not install the command:\n%s", wired)
				}

				// unwire: the previous value comes back byte for byte (the literal null included).
				code, out, errStr = runCLI(t, env, "", "unwire", "--host", tc.host)
				if code != 0 {
					t.Fatalf("unwire %s: code=%d err=%q", tc.host, code, errStr)
				}
				// A status line without a command has no command to name: the line names the file
				// that got the setting back instead of ending in an empty ": ".
				if want := "unwired " + tc.host + " and restored the previous statusLine setting in " + sp + "\n"; out != want {
					t.Fatalf("unwire output = %q, want %q", out, want)
				}
				if strings.Contains(errStr, "could not be restored") {
					t.Fatalf("unwire must not warn about the restored backup: %q", errStr)
				}
				if got := readCLISettings(t, sp); got != doc {
					t.Fatalf("unwired %s differs from its original\n got: %q\nwant: %q", tc.host, got, doc)
				}
				if _, err := os.Stat(files[0]); !os.IsNotExist(err) {
					t.Fatalf("the backup must go with the restore (stat err=%v)", err)
				}
				// doctor: back to the existing choice, no backup.
				code, out, _ = runCLI(t, env, "", "doctor", "--host", tc.host, "--json")
				var after port.DoctorReport
				if code != 0 || json.Unmarshal([]byte(out), &after) != nil {
					t.Fatalf("doctor after unwire: code=%d out=%s", code, out)
				}
				if len(after.Hosts) != 1 || after.Hosts[0].Wired || !after.Hosts[0].ForeignOwner {
					t.Fatalf("doctor after unwire = %+v, want the existing choice back", after.Hosts)
				}
			})
		}
	}
}

// TestCLIQwenManagesTheTopLevelStatusLine: Qwen's next-generation CLI (@qwen-code/cli 1.0) reads
// the TOP-LEVEL `statusLine` of settings.json, the classic CLI (0.x) reads `ui.statusLine`, and
// both share the file. wire/doctor/unwire were hard-wired to the nested key, so a next-gen
// install's third-party status line was invisible: doctor said "not wired", `wire` added a nested
// entry the host never reads and claimed success. The contract now holds for the slot the host
// reads: exit 3 over a top-level third party, --replace with a backup, a byte-exact restore, and
// a refusal that names both keys when both slots hold a status line.
func TestCLIQwenManagesTheTopLevelStatusLine(t *testing.T) {
	const other = "/usr/local/bin/other-hud"
	const top = "{\n  \"theme\": \"dark\",\n  \"statusLine\": { \"type\": \"command\", \"command\": \"" + other + "\", \"padding\": 0 }\n}\n"
	write := func(t *testing.T, home, doc string) string {
		t.Helper()
		sp := filepath.Join(home, ".qwen", "settings.json")
		if err := os.MkdirAll(filepath.Dir(sp), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(sp, []byte(doc), 0o600); err != nil {
			t.Fatal(err)
		}
		return sp
	}

	t.Run("top-level third party", func(t *testing.T) {
		home := t.TempDir()
		env := commandHostCLIEnv(t, home)
		sp := write(t, home, top)

		code, out, _ := runCLI(t, env, "", "doctor", "--host", "qwen", "--json")
		var rep port.DoctorReport
		if code != 0 || json.Unmarshal([]byte(out), &rep) != nil {
			t.Fatalf("doctor: code=%d out=%s", code, out)
		}
		if len(rep.Hosts) != 1 || rep.Hosts[0].Wired || !rep.Hosts[0].ForeignOwner || rep.Hosts[0].Command != other {
			t.Fatalf("doctor over a top-level third party = %+v, want ForeignOwner with its command", rep.Hosts)
		}
		if code, out, _ := runCLI(t, env, "", "wire", "--host", "qwen"); code != 3 || strings.Contains(out, "wired") {
			t.Fatalf("wire over a top-level third party: code=%d out=%q, want exit 3", code, out)
		}
		if got := readCLISettings(t, sp); got != top {
			t.Fatalf("the refused wire changed the file:\n%s", got)
		}
		if code, _, errStr := runCLI(t, env, "", "wire", "--host", "qwen", "--replace"); code != 0 {
			t.Fatalf("wire --replace: code=%d err=%q", code, errStr)
		}
		if wired := readCLISettings(t, sp); !strings.Contains(wired, "render --host qwen") || strings.Contains(wired, `"ui"`) || strings.Contains(wired, other) {
			t.Fatalf("wire --replace must manage the top-level slot only:\n%s", wired)
		}
		if len(hostBackupFiles(t, home, "qwen")) != 1 {
			t.Fatalf("wire --replace must leave one backup")
		}
		code, out, errStr := runCLI(t, env, "", "unwire", "--host", "qwen")
		if code != 0 || !strings.Contains(out, "restored previous statusLine: "+other) {
			t.Fatalf("unwire: code=%d out=%q err=%q", code, out, errStr)
		}
		if got := readCLISettings(t, sp); got != top {
			t.Fatalf("unwire did not restore byte for byte\n got: %q\nwant: %q", got, top)
		}
	})

	t.Run("top-level agent-hud is unwired", func(t *testing.T) {
		home := t.TempDir()
		env := commandHostCLIEnv(t, home)
		sp := write(t, home, "{\n  \"statusLine\": { \"type\": \"command\", \"command\": \"/bin/agent-hud render --host qwen\" }\n}\n")
		code, out, _ := runCLI(t, env, "", "doctor", "--host", "qwen", "--json")
		var rep port.DoctorReport
		if code != 0 || json.Unmarshal([]byte(out), &rep) != nil || len(rep.Hosts) != 1 || !rep.Hosts[0].Wired {
			t.Fatalf("doctor over a top-level agent-hud entry = %s, want Wired", out)
		}
		code, out, errStr := runCLI(t, env, "", "unwire", "--host", "qwen")
		if code != 0 {
			t.Fatalf("unwire: code=%d err=%q", code, errStr)
		}
		if got := readCLISettings(t, sp); strings.Contains(got, "agent-hud") {
			t.Fatalf("unwire claimed success and left agent-hud's top-level entry behind:\n%s\nout=%q", got, out)
		}
	})

	t.Run("both slots: refused with both keys named, in wire and unwire", func(t *testing.T) {
		home := t.TempDir()
		env := commandHostCLIEnv(t, home)
		const both = "{\n  \"statusLine\": { \"command\": \"" + other + "\" },\n  \"ui\": { \"statusLine\": { \"command\": \"/bin/agent-hud render --host qwen\" } }\n}\n"
		sp := write(t, home, both)
		for _, args := range [][]string{{"wire", "--host", "qwen"}, {"wire", "--host", "qwen", "--replace"}, {"unwire", "--host", "qwen"}} {
			code, out, errStr := runCLI(t, env, "", args...)
			if code == 0 || code == 3 || strings.Contains(out, "wired") {
				t.Fatalf("%v on a two-slot document: code=%d out=%q, want the explained refusal", args, code, out)
			}
			for _, want := range []string{"statusLine", "ui.statusLine", "remove"} {
				if !strings.Contains(errStr, want) {
					t.Fatalf("%v: the refusal must mention %q: %q", args, want, errStr)
				}
			}
			if strings.Contains(errStr, "internal error") {
				t.Fatalf("%v: the refusal must not be an internal error: %q", args, errStr)
			}
		}
		if got := readCLISettings(t, sp); got != both {
			t.Fatalf("a refused command changed the file:\n%s", got)
		}
		if !noBackups(t, home) {
			t.Fatalf("a refused wire left a backup behind")
		}
		code, out, _ := runCLI(t, env, "", "doctor", "--host", "qwen", "--json")
		var rep port.DoctorReport
		if code != 0 || json.Unmarshal([]byte(out), &rep) != nil || len(rep.Hosts) != 1 {
			t.Fatalf("doctor: code=%d out=%s", code, out)
		}
		if rep.Hosts[0].Wired || rep.Hosts[0].StatusMessage == "not wired" || !strings.Contains(rep.Hosts[0].StatusMessage, "ui.statusLine") {
			t.Fatalf("doctor on a two-slot document = %+v, want neither wired nor a bare not wired", rep.Hosts[0])
		}
	})
}
