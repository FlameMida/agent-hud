package settings_test

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/BurntSushi/toml"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/settings"
	"github.com/FlameMida/agent-hud/internal/port"
)

// TestALineThatMerelyMentionsAgentHUDIsSomebodyElses: a third-party status line whose command
// contains "agent-hud" as part of a longer name (a plug-in under /opt/agent-hud-plugins/) is
// treated like any third party's line on every host: reported as foreign, refused by wire and by
// unwire with the file untouched, backed up by wire --replace, and brought back by unwire. It
// used to be taken for agent-hud's own: wire overwrote it without a backup and unwire deleted it.
func TestALineThatMerelyMentionsAgentHUDIsSomebodyElses(t *testing.T) {
	const foreign = "/opt/agent-hud-plugins/starship-statusline"
	type fixture struct {
		path     func(home, cfgHome string) string
		existing string
		foreign  string
		keep     string // an unrelated setting that must come through everything
	}
	at := func(rel ...string) func(string, string) string {
		return func(home, _ string) string { return filepath.Join(append([]string{home}, rel...)...) }
	}
	fixtures := map[string]fixture{
		"claude": {
			path:     at(".claude", "settings.json"),
			existing: "{\n  \"statusLine\": { \"type\": \"command\", \"command\": \"" + foreign + "\" },\n  \"theme\": \"dark\"\n}\n",
			foreign:  foreign,
			keep:     `"theme": "dark"`,
		},
		"agy": {
			path:     at(".gemini", "antigravity-cli", "settings.json"),
			existing: "{\"statusLine\":{\"command\":\"" + foreign + "\",\"enabled\":true},\"theme\":\"dark\"}",
			foreign:  foreign,
			keep:     `"theme": "dark"`,
		},
		"kimi": {
			path:     at(".kimi-code", "tui.toml"),
			existing: "# Kimi TUI config\n[status_line]\ncommand = \"" + foreign + " --kimi\"\nitems = [\"model\"]\n",
			foreign:  foreign + " --kimi",
			keep:     "items = [\"model\"]",
		},
		"qwen": {
			path:     at(".qwen", "settings.json"),
			existing: "{\n  \"theme\": \"dark\",\n  \"ui\": {\n    \"statusLine\": { \"type\": \"command\", \"command\": \"" + foreign + "\" },\n    \"showTips\": false\n  }\n}\n",
			foreign:  foreign,
			keep:     `"showTips": false`,
		},
		"cursor": {
			path:     at("xdg-config", "cursor", "cli-config.json"),
			existing: "{\n  \"version\": 1,\n  \"statusLine\": { \"type\": \"command\", \"command\": \"" + foreign + "\", \"padding\": 2 }\n}\n",
			foreign:  foreign,
			keep:     `"version": 1`,
		},
		"grok": {
			path:     at(".grok", "config.toml"),
			existing: "# Grok Build config\n[ui.status_line]\ntype = \"command\"\ncommand = \"" + foreign + " --grok\"\n\n[ui]\ntheme = \"dark\"\n",
			foreign:  foreign + " --grok",
			keep:     "theme = \"dark\"",
		},
		"copilot": {
			path:     at(".copilot", "settings.json"),
			existing: "// Copilot CLI settings\n{\n  // keep this comment\n  \"statusLine\": { \"type\": \"command\", \"command\": \"" + foreign + "\" },\n  \"enableAutoUpdate\": true\n}\n",
			foreign:  foreign,
			keep:     `"enableAutoUpdate": true`,
		},
	}
	for host, fx := range fixtures {
		t.Run(host, func(t *testing.T) {
			home := t.TempDir()
			cfgHome := filepath.Join(home, "xdg-config")
			env := isolatedEnv(home, cfgHome)
			sp := fx.path(home, cfgHome)
			writeFile(t, sp, fx.existing)
			store := settings.NewJSONSettingsStore(settings.WithEnv(env))

			// Inspect names the third party, not agent-hud.
			st, err := store.Inspect(host)
			if err != nil {
				t.Fatalf("Inspect: %v", err)
			}
			if !st.ForeignOwner || st.Wired || st.Command != fx.foreign {
				t.Fatalf("status = %+v, want ForeignOwner=true, Wired=false, Command=%q", st, fx.foreign)
			}
			// Wire without --replace refuses, and so does unwire; the file is as it was.
			if _, err := store.WireWithOptions(host, testBin, port.WireOptions{}); !errors.Is(err, port.ErrForeignStatusLine) {
				t.Fatalf("wire without replace err = %v, want ErrForeignStatusLine", err)
			}
			if _, err := store.Unwire(host); !errors.Is(err, port.ErrForeignStatusLine) {
				t.Fatalf("unwire err = %v, want ErrForeignStatusLine", err)
			}
			if got := readFileT(t, sp); got != fx.existing {
				t.Fatalf("a refused command changed the file:\n got: %q\nwant: %q", got, fx.existing)
			}
			// Wire --replace backs the third party's line up and puts agent-hud's in its place.
			res, err := store.WireWithOptions(host, testBin, port.WireOptions{Replace: true})
			if err != nil || !res.Replaced || res.BackupPath == "" {
				t.Fatalf("wire --replace = %+v, %v; want Replaced=true and a backup", res, err)
			}
			if st, err = store.Inspect(host); err != nil || !st.Wired || st.ForeignOwner {
				t.Fatalf("status after wire = %+v, %v, want Wired=true", st, err)
			}
			// Unwire brings the third party's line back, agent-hud's is gone, the rest is there.
			un, err := store.Unwire(host)
			if err != nil || !un.RestoredBackup || un.RestoredCommand != fx.foreign {
				t.Fatalf("unwire = %+v, %v; want the restore of %q", un, err, fx.foreign)
			}
			got := readFileT(t, sp)
			if !strings.Contains(got, fx.foreign) || strings.Contains(got, testBin) || !strings.Contains(got, fx.keep) {
				t.Fatalf("unwired file lost something:\n got: %q\nwant the command %q, no %q, and %q", got, fx.foreign, testBin, fx.keep)
			}
			if st, _ := store.Inspect(host); st.BackupExists || st.Wired {
				t.Fatalf("status after unwire = %+v, want no backup left and not wired", st)
			}
		})
	}
}

// TestUnwireCodexKeepsAMCPServerThatIsNotAgentHUDs: [mcp_servers.agent-hud] is removed only when
// its command runs the agent-hud program. A server of that name that the user pointed at
// something else while wired, an npm package whose name merely contains agent-hud, stays.
func TestUnwireCodexKeepsAMCPServerThatIsNotAgentHUDs(t *testing.T) {
	home := t.TempDir()
	env := isolatedEnv(home, filepath.Join(home, "xdg-config"))
	sp := filepath.Join(env["CODEX_HOME"], "config.toml")
	writeFile(t, sp, "# my config\nmodel = \"gpt-5\"\n")
	store := settings.NewJSONSettingsStore(settings.WithEnv(env))
	if _, err := store.WireWithOptions("codex", testBin, port.WireOptions{}); err != nil {
		t.Fatalf("wire codex: %v", err)
	}
	wired := readFileT(t, sp)
	var doc struct {
		MCP map[string]struct {
			Command string `toml:"command"`
		} `toml:"mcp_servers"`
	}
	if _, err := toml.Decode(wired, &doc); err != nil || doc.MCP["agent-hud"].Command != testBin {
		t.Fatalf("wired config has no agent-hud MCP server running %q:\n%s\n%v", testBin, wired, err)
	}
	// The user repoints the server while wired.
	const theirs = "npx -y @tools/agent-hud-mcp"
	if strings.Count(wired, testBin) != 1 {
		t.Fatalf("the binary is spelled %d times in the wired config, want once:\n%s", strings.Count(wired, testBin), wired)
	}
	writeFile(t, sp, strings.Replace(wired, testBin, theirs, 1))

	un, err := store.Unwire("codex")
	if err != nil {
		t.Fatalf("unwire codex: %v", err)
	}
	if un.RestoredBackup {
		t.Fatalf("unwire restored a backup, want none: %+v", un)
	}
	got := readFileT(t, sp)
	if _, err := toml.Decode(got, &doc); err != nil || doc.MCP["agent-hud"].Command != theirs {
		t.Fatalf("the user's MCP server was not kept:\n%s\n%v", got, err)
	}
	if !strings.Contains(got, "# my config") || !strings.Contains(got, `model = "gpt-5"`) {
		t.Fatalf("unwire lost the rest of the config:\n%s", got)
	}
	if st, err := store.Inspect("codex"); err != nil || st.Wired {
		t.Fatalf("status after unwire = %+v, %v, want not wired", st, err)
	}
}

// TestABareAgentHUDArgumentIsSomebodyElses: a third-party status line that carries "agent-hud" as a
// bare argument (my-status --label agent-hud) or as a quoted label (echo "agent-hud" | my-status)
// is treated like any third party's line on every host that goes through the ownership check. It
// used to be read as agent-hud's own because the word was delimited by whitespace or a quote:
// doctor said "wired", wire overwrote it without a conflict and without a backup, and unwire
// deleted it (Copilot's settings.json became {}).
func TestABareAgentHUDArgumentIsSomebodyElses(t *testing.T) {
	type fixture struct {
		path     func(home, cfgHome string) string
		existing string
		foreign  string
		keep     string // an unrelated setting that must come through everything
		// reformats: the host's store rewrites the whole document through encoding/json when it
		// restores, so the unwired file holds the same settings in a new layout.
		reformats bool
	}
	at := func(rel ...string) func(string, string) string {
		return func(home, _ string) string { return filepath.Join(append([]string{home}, rel...)...) }
	}
	const bare = "my-status --label agent-hud"
	const quoted = `echo "agent-hud" | my-status`
	fixtures := map[string]fixture{
		"copilot/bare-argument": {
			path:     at(".copilot", "settings.json"),
			existing: "{\"statusLine\":{\"type\":\"command\",\"command\":\"" + bare + "\"},\"enableAutoUpdate\":true}\n",
			foreign:  bare,
			keep:     `"enableAutoUpdate":true`,
		},
		"copilot/quoted-label": {
			path:     at(".copilot", "settings.json"),
			existing: "// Copilot CLI settings\n{\n  \"statusLine\": { \"type\": \"command\", \"command\": \"echo \\\"agent-hud\\\" | my-status\" }\n}\n",
			foreign:  quoted,
			keep:     "// Copilot CLI settings",
		},
		"qwen/bare-argument": {
			path:     at(".qwen", "settings.json"),
			existing: "{\n  \"theme\": \"dark\",\n  \"ui\": {\n    \"statusLine\": { \"type\": \"command\", \"command\": \"" + bare + "\" },\n    \"showTips\": false\n  }\n}\n",
			foreign:  bare,
			keep:     `"showTips": false`,
		},
		"qwen/quoted-label": {
			path:     at(".qwen", "settings.json"),
			existing: "{\n  \"ui\": { \"statusLine\": { \"type\": \"command\", \"command\": \"echo 'agent-hud' | my-status\" } }\n}\n",
			foreign:  "echo 'agent-hud' | my-status",
			keep:     `"type": "command"`,
		},
		"claude/bare-argument": {
			path:      at(".claude", "settings.json"),
			existing:  "{\n  \"statusLine\": { \"type\": \"command\", \"command\": \"ccstatusline --name agent-hud\" },\n  \"model\": \"sonnet\"\n}\n",
			foreign:   "ccstatusline --name agent-hud",
			keep:      `"model": "sonnet"`,
			reformats: true,
		},
	}
	for name, fx := range fixtures {
		host := strings.SplitN(name, "/", 2)[0]
		t.Run(name, func(t *testing.T) {
			home := t.TempDir()
			cfgHome := filepath.Join(home, "xdg-config")
			env := isolatedEnv(home, cfgHome)
			sp := fx.path(home, cfgHome)
			writeFile(t, sp, fx.existing)
			store := settings.NewJSONSettingsStore(settings.WithEnv(env))

			// Inspect names the third party, not agent-hud.
			st, err := store.Inspect(host)
			if err != nil {
				t.Fatalf("Inspect: %v", err)
			}
			if !st.ForeignOwner || st.Wired || st.Command != fx.foreign {
				t.Fatalf("status = %+v, want ForeignOwner=true, Wired=false, Command=%q", st, fx.foreign)
			}
			// The default bind and the unbind both refuse, and the file is byte-identical.
			if _, err := store.WireWithOptions(host, testBin, port.WireOptions{}); !errors.Is(err, port.ErrForeignStatusLine) {
				t.Fatalf("wire without replace err = %v, want ErrForeignStatusLine", err)
			}
			if _, err := store.Unwire(host); !errors.Is(err, port.ErrForeignStatusLine) {
				t.Fatalf("unwire err = %v, want ErrForeignStatusLine", err)
			}
			if got := readFileT(t, sp); got != fx.existing {
				t.Fatalf("a refused command changed the file:\n got: %q\nwant: %q", got, fx.existing)
			}
			if _, err := os.Stat(filepath.Join(env["XDG_DATA_HOME"], "agent-hud", "backups", host+"-statusline.json")); !os.IsNotExist(err) {
				t.Fatalf("a refused wire left a backup behind (stat err=%v)", err)
			}
			// Wire --replace backs the third party's line up and puts agent-hud's in its place.
			res, err := store.WireWithOptions(host, testBin, port.WireOptions{Replace: true})
			if err != nil || !res.Replaced || res.BackupPath == "" {
				t.Fatalf("wire --replace = %+v, %v; want Replaced=true and a backup", res, err)
			}
			if _, err := os.Stat(res.BackupPath); err != nil {
				t.Fatalf("the backup named by the result does not exist: %v", err)
			}
			if st, err = store.Inspect(host); err != nil || !st.Wired || st.ForeignOwner {
				t.Fatalf("status after wire = %+v, %v, want Wired=true", st, err)
			}
			// Unwire brings the third party's line back; where the store edits in place, the file is
			// exactly what it was.
			un, err := store.Unwire(host)
			if err != nil || !un.RestoredBackup || un.RestoredCommand != fx.foreign {
				t.Fatalf("unwire = %+v, %v; want the restore of %q", un, err, fx.foreign)
			}
			got := readFileT(t, sp)
			if fx.reformats {
				// Only the settings can be compared, not the bytes: the document is re-encoded, so
				// the command is read back out of it rather than looked for as text.
				var root struct {
					StatusLine struct {
						Command string `json:"command"`
					} `json:"statusLine"`
				}
				if err := json.Unmarshal([]byte(got), &root); err != nil {
					t.Fatalf("the unwired file does not parse: %v\n%s", err, got)
				}
				if root.StatusLine.Command != fx.foreign {
					t.Fatalf("the unwired statusLine command = %q, want %q:\n%s", root.StatusLine.Command, fx.foreign, got)
				}
				if strings.Contains(got, testBin) || !strings.Contains(got, fx.keep) {
					t.Fatalf("the unwired file lost something:\n got: %q\nwant no %q, and %q", got, testBin, fx.keep)
				}
			} else if got != fx.existing {
				t.Fatalf("the restored file differs from the original:\n got: %q\nwant: %q", got, fx.existing)
			}
			if st, _ := store.Inspect(host); st.BackupExists || st.Wired || !st.ForeignOwner {
				t.Fatalf("status after unwire = %+v, want no backup left and the third party's line", st)
			}
		})
	}
}

// TestUnwireCodexKeepsAMCPServerWhoseCommandMerelyMentionsAgentHUD: [mcp_servers.agent-hud] is
// removed by unwire only when its command runs the agent-hud program. A wrapper whose command
// line carries the letters as a bare argument (my-wrapper --name agent-hud) used to pass that
// check, and the user's whole MCP server table was deleted.
func TestUnwireCodexKeepsAMCPServerWhoseCommandMerelyMentionsAgentHUD(t *testing.T) {
	for name, theirs := range map[string]string{
		"bare-argument": "my-wrapper --name agent-hud",
		// A double quote cannot sit unescaped inside a TOML basic string; a single-quoted label
		// is the spelling a quoted label takes in config.toml.
		"quoted-label": "echo 'agent-hud' | my-wrapper",
	} {
		t.Run(name, func(t *testing.T) {
			home := t.TempDir()
			env := isolatedEnv(home, filepath.Join(home, "xdg-config"))
			sp := filepath.Join(env["CODEX_HOME"], "config.toml")
			writeFile(t, sp, "# my config\nmodel = \"gpt-5\"\n")
			store := settings.NewJSONSettingsStore(settings.WithEnv(env))
			if _, err := store.WireWithOptions("codex", testBin, port.WireOptions{}); err != nil {
				t.Fatalf("wire codex: %v", err)
			}
			wired := readFileT(t, sp)
			// The user repoints the server's command while wired; the agent-hud arguments stay.
			if strings.Count(wired, testBin) != 1 {
				t.Fatalf("the binary is spelled %d times in the wired config, want once:\n%s", strings.Count(wired, testBin), wired)
			}
			writeFile(t, sp, strings.Replace(wired, testBin, theirs, 1))

			un, err := store.Unwire("codex")
			if err != nil {
				t.Fatalf("unwire codex: %v", err)
			}
			if un.RestoredBackup {
				t.Fatalf("unwire restored a backup, want none: %+v", un)
			}
			got := readFileT(t, sp)
			var doc struct {
				MCP map[string]struct {
					Command string   `toml:"command"`
					Args    []string `toml:"args"`
				} `toml:"mcp_servers"`
			}
			if _, err := toml.Decode(got, &doc); err != nil {
				t.Fatalf("unwired config does not parse:\n%s\n%v", got, err)
			}
			srv, ok := doc.MCP["agent-hud"]
			if !ok || srv.Command != theirs {
				t.Fatalf("the user's MCP server was not kept (present=%v, command=%q, want %q):\n%s", ok, srv.Command, theirs, got)
			}
			if len(srv.Args) == 0 || srv.Args[0] != "mcp" {
				t.Fatalf("the MCP server's args were not kept: %v", srv.Args)
			}
			if !strings.Contains(got, "# my config") || !strings.Contains(got, `model = "gpt-5"`) {
				t.Fatalf("unwire lost the rest of the config:\n%s", got)
			}
			if strings.Contains(got, "status_line_provider") {
				t.Fatalf("unwire left the status line provider it owns behind:\n%s", got)
			}
			if st, err := store.Inspect("codex"); err != nil || st.Wired {
				t.Fatalf("status after unwire = %+v, %v, want not wired", st, err)
			}
		})
	}
}

// TestAWiredLineIsOursHoweverTheBinaryPathIsSpelled: the command-position check is a shell lexer,
// but wire itself spells the binary path unquoted unless it holds one of the characters
// formatRenderCommand quotes — a backtick, a backslash or a carriage return in the data directory
// gets through bare. Such a line is the one wire wrote, and must read as agent-hud's own right
// after wire: doctor reports it wired and unwire takes it back. A backtick that nothing closes used
// to make the whole line "impossible to split", so the line wire had just written read as a third
// party's and unwire refused it with exit 3.
func TestAWiredLineIsOursHoweverTheBinaryPathIsSpelled(t *testing.T) {
	for name, bin := range map[string]string{
		"backtick":        "/home/neo/data/bt`dir/agent-hud/bin/agent-hud",
		"two-backticks":   "/home/neo/data/a`b`c/agent-hud/bin/agent-hud",
		"backslash":       `/home/neo/data/back\slash/agent-hud/bin/agent-hud`,
		"carriage-return": "/home/neo/data/car\rriage/agent-hud/bin/agent-hud",
		"newline":         "/home/neo/data/new\nline/agent-hud/bin/agent-hud",
		"quoted":          "/home/neo/data/with space/agent-hud/bin/agent-hud",
	} {
		t.Run(name, func(t *testing.T) {
			home := t.TempDir()
			env := isolatedEnv(home, filepath.Join(home, "xdg-config"))
			store := settings.NewJSONSettingsStore(settings.WithEnv(env))
			for _, host := range []string{"claude", "agy"} {
				if _, err := store.WireWithOptions(host, bin, port.WireOptions{}); err != nil {
					t.Fatalf("wire %s with %q: %v", host, bin, err)
				}
				st, err := store.Inspect(host)
				if err != nil || !st.Wired || st.ForeignOwner {
					t.Fatalf("%s: status after wire = %+v, %v, want Wired=true", host, st, err)
				}
				un, err := store.Unwire(host)
				if err != nil || un.RestoredBackup {
					t.Fatalf("%s: unwire = %+v, %v; want the plain removal of wire's own line", host, un, err)
				}
				if st, err = store.Inspect(host); err != nil || st.Wired {
					t.Fatalf("%s: status after unwire = %+v, %v, want not wired", host, st, err)
				}
			}
		})
	}
}
