package jsonc_test

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/FlameMida/agent-hud/internal/adapter/inbound/cli"
)

// runConfigCLI runs `agent-hud config <args...>` and fails the test on a non-zero exit code.
func runConfigCLI(t *testing.T, env map[string]string, args ...string) string {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := cli.Run(context.Background(), append([]string{"config"}, args...), strings.NewReader(""), &stdout, &stderr, env)
	if code != 0 {
		t.Fatalf("config %s: exit code %d\nstdout:\n%s\nstderr:\n%s", strings.Join(args, " "), code, stdout.String(), stderr.String())
	}
	return stdout.String()
}

// TestConfigSetThenUnsetReturnsTheDocument runs the regression of the config Store through the real
// command line: a `config set` followed by a `config unset` used to cost the document its note on
// the opening brace (`{ /* file note: see docs */ }` came back as `{\n}`), its trailing comma, or
// the blank line behind an end-of-line comment. Every comment and every byte survive both commands.
func TestConfigSetThenUnsetReturnsTheDocument(t *testing.T) {
	for _, tc := range []struct{ name, in string }{
		{"a note on the opening brace", "{ /* file note: see docs */ }\n"},
		{"a note on the opening brace, written for Windows", "{ /* file note: see docs */ }\r\n"},
		{"a trailing comma", "{\n  \"preset\": \"full\",\n}\n"},
		{"a trailing comma behind an end-of-line comment", "{\n  \"preset\": \"full\", // eol\n}\n"},
		{"an end-of-line comment", "// h\n{\n  \"preset\": \"full\" // eol\n}\n"},
		{"an end-of-line comment and a blank line", "{\n  \"preset\": \"full\" // eol\n\n}\n"},
		{"a footer", "{\n  \"preset\": \"full\",\n  // footer\n}\n"},
		{"footer lines in front of a blank line", "{\n  \"preset\": \"full\",\n  // one\n  // two\n\n}\n"},
		{"a line comment on the opening brace", "{ // file note\n  \"preset\": \"full\"\n}\n"},
		{"a lead comment on the last setting", "{\n  \"preset\": \"full\",\n\n  // the theme\n  \"theme\": {\n    \"icons\": \"emoji\"\n  }\n}\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfgHome := t.TempDir()
			cfgDir := filepath.Join(cfgHome, "agent-hud")
			if err := os.MkdirAll(cfgDir, 0o700); err != nil {
				t.Fatalf("mkdir: %v", err)
			}
			cfgPath := filepath.Join(cfgDir, "config.jsonc")
			if err := os.WriteFile(cfgPath, []byte(tc.in), 0o600); err != nil {
				t.Fatalf("write config.jsonc: %v", err)
			}
			env := map[string]string{"XDG_CONFIG_HOME": cfgHome, "PWD": t.TempDir()}

			runConfigCLI(t, env, "set", "locale=en", "hudLocale=inherit")
			wired := readCLIConfig(t, cfgPath)
			if eolOfDoc(tc.in) == "\r\n" && strings.Count(wired, "\n") != strings.Count(wired, "\r\n") {
				t.Errorf("config set mixed the line endings:\n%q", wired)
			}
			for _, comment := range cliCommentsIn(tc.in) {
				if strings.Count(wired, comment) < strings.Count(tc.in, comment) {
					t.Errorf("config set lost the comment %q:\n%s", comment, wired)
				}
			}
			if out := runConfigCLI(t, env, "get", "locale"); !strings.Contains(out, "en") {
				t.Errorf("config get locale after set printed %q", out)
			}

			runConfigCLI(t, env, "unset", "hudLocale", "locale")
			if got := readCLIConfig(t, cfgPath); got != tc.in {
				t.Errorf("config set followed by config unset changed the document:\n got: %q\nwant: %q", got, tc.in)
			}

			// The undo backup `config unset` wrote holds the wired document, byte for byte.
			runConfigCLI(t, env, "undo")
			if got := readCLIConfig(t, cfgPath); got != wired {
				t.Errorf("config undo did not bring the wired document back:\n got: %q\nwant: %q", got, wired)
			}
		})
	}
}

// TestConfigUnsetKeepsTheCommentsOfTheDocument: removing a setting of the user's own takes the
// comments written on its line, and nothing else.
func TestConfigUnsetKeepsTheCommentsOfTheDocument(t *testing.T) {
	for _, tc := range []struct{ name, in, want string }{
		{
			name: "a comment behind the previous setting's comma",
			in:   "{\n  \"preset\": \"full\", // keep\n  \"locale\": \"en\"\n}\n",
			want: "{\n  \"preset\": \"full\", // keep\n}\n",
		},
		{
			name: "a footer in front of the closing brace",
			in:   "{\n  \"locale\": \"en\",\n  // footer\n}\n",
			want: "{\n  // footer\n}\n",
		},
		{
			name: "a note on the opening brace",
			in:   "{ // file note\n  \"locale\": \"en\"\n}\n",
			want: "{ // file note\n}\n",
		},
		{
			name: "the comment on the removed setting's line goes with it",
			in:   "{\n  \"preset\": \"full\",\n  \"locale\": \"en\" // mine\n}\n",
			want: "{\n  \"preset\": \"full\"\n}\n",
		},
		{
			name: "a trailing comma stays",
			in:   "{\n  \"preset\": \"full\",\n  \"locale\": \"en\",\n}\n",
			want: "{\n  \"preset\": \"full\",\n}\n",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfgHome := t.TempDir()
			cfgDir := filepath.Join(cfgHome, "agent-hud")
			if err := os.MkdirAll(cfgDir, 0o700); err != nil {
				t.Fatalf("mkdir: %v", err)
			}
			cfgPath := filepath.Join(cfgDir, "config.jsonc")
			if err := os.WriteFile(cfgPath, []byte(tc.in), 0o600); err != nil {
				t.Fatalf("write config.jsonc: %v", err)
			}
			env := map[string]string{"XDG_CONFIG_HOME": cfgHome, "PWD": t.TempDir()}
			runConfigCLI(t, env, "unset", "locale")
			if got := readCLIConfig(t, cfgPath); got != tc.want {
				t.Errorf("config unset:\n got: %q\nwant: %q", got, tc.want)
			}
		})
	}
}

func readCLIConfig(t *testing.T, cfgPath string) string {
	t.Helper()
	b, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatalf("read %s: %v", cfgPath, err)
	}
	return string(b)
}

func eolOfDoc(doc string) string {
	if strings.Contains(doc, "\r\n") {
		return "\r\n"
	}
	return "\n"
}

// cliCommentsIn lists the comments of a JSONC document.
func cliCommentsIn(doc string) []string {
	var out []string
	start := 0
	inLine, inBlock := false, false
	for i := 0; i < len(doc); i++ {
		switch {
		case inLine:
			if doc[i] == '\n' {
				inLine = false
				out = append(out, doc[start:i])
			}
		case inBlock:
			if strings.HasPrefix(doc[i:], "*/") {
				inBlock = false
				out = append(out, doc[start:i+2])
			}
		case strings.HasPrefix(doc[i:], "//"):
			start, inLine = i, true
		case strings.HasPrefix(doc[i:], "/*"):
			start, inBlock = i, true
		}
	}
	return out
}
