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

// Below: `config unset` and `config set` on documents whose layout a removal used to change, run
// through the real command line. The rules are the Store's (store_removal_test.go); this is the
// same through the binary's front door, undo backup included.

// configCLIWith writes config.jsonc into a fresh config home and returns the environment that makes
// the CLI see it, with the path of the file.
func configCLIWith(t *testing.T, doc string) (map[string]string, string) {
	t.Helper()
	cfgHome := t.TempDir()
	cfgDir := filepath.Join(cfgHome, "agent-hud")
	if err := os.MkdirAll(cfgDir, 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	cfgPath := filepath.Join(cfgDir, "config.jsonc")
	if err := os.WriteFile(cfgPath, []byte(doc), 0o600); err != nil {
		t.Fatalf("write config.jsonc: %v", err)
	}
	return map[string]string{"XDG_CONFIG_HOME": cfgHome, "PWD": t.TempDir()}, cfgPath
}

// cliExitCode runs `agent-hud config <args...>` and returns its exit code.
func cliExitCode(t *testing.T, env map[string]string, args ...string) int {
	t.Helper()
	var stdout, stderr bytes.Buffer
	return cli.Run(context.Background(), append([]string{"config"}, args...), strings.NewReader(""), &stdout, &stderr, env)
}

// withCLIEOL rewrites a document written with "\n" in another line ending.
func withCLIEOL(doc, eol string) string {
	if eol == "\n" {
		return doc
	}
	return strings.ReplaceAll(doc, "\n", eol)
}

// TestConfigUnsetKeepsTheLinesInFrontOfTheTrailingComma: the last setting is unset while the
// document's trailing comma stands on a line of its own, behind a blank line and a comment. Unwire
// took the blank line, the comment and the comma along with the setting; the comma now keeps its
// line, and the undo backup holds the document as it was.
func TestConfigUnsetKeepsTheLinesInFrontOfTheTrailingComma(t *testing.T) {
	for _, eol := range []string{"\n", "\r\n"} {
		spelling := "LF"
		if eol == "\r\n" {
			spelling = "CRLF"
		}
		for _, tc := range []struct{ name, in, want string }{
			{"a blank line in front of the comma",
				"{\n  \"locale\": \"en\",\n  \"preset\": \"full\" // c\n\n,\n}\n",
				"{\n  \"locale\": \"en\"\n\n,\n}\n"},
			{"a comment behind the comma",
				"{\n  \"locale\": \"en\",\n  \"preset\": \"full\"\n\n, // keep\n}\n",
				"{\n  \"locale\": \"en\"\n\n, // keep\n}\n"},
			{"the setting in front has a comma of its own",
				"{\n  \"locale\": \"en\" // c\n,\n  \"preset\": \"full\"\n\n, // keep\n}\n",
				"{\n  \"locale\": \"en\" // c\n,\n\n // keep\n}\n"},
		} {
			t.Run(tc.name+" "+spelling, func(t *testing.T) {
				in, want := withCLIEOL(tc.in, eol), withCLIEOL(tc.want, eol)
				env, cfgPath := configCLIWith(t, in)

				runConfigCLI(t, env, "unset", "preset")
				if got := readCLIConfig(t, cfgPath); got != want {
					t.Errorf("config unset:\n got: %q\nwant: %q", got, want)
				}
				// Unsetting what is not there changes nothing.
				runConfigCLI(t, env, "unset", "preset")
				if got := readCLIConfig(t, cfgPath); got != want {
					t.Errorf("config unset twice:\n got: %q\nwant: %q", got, want)
				}
				// The undo backup holds the document as it was.
				runConfigCLI(t, env, "undo")
				if got := readCLIConfig(t, cfgPath); got != in {
					t.Errorf("config undo:\n got: %q\nwant: %q", got, in)
				}
			})
		}
	}
}

// TestConfigCommandsAcceptFileEndingInsideLineComment: a config.jsonc whose last line is a comment
// with no line break behind it is valid, and every config command works on it. The commands used
// to refuse the file ("parsing comment: unexpected EOF"). Whatever is written ends with the line
// break the comment lacked; what is only read is not touched.
func TestConfigCommandsAcceptFileEndingInsideLineComment(t *testing.T) {
	const in = "{ // file note\n  \"locale\": \"en\" // the locale\n} // end of file"
	for _, eol := range []string{"\n", "\r\n"} {
		doc := withCLIEOL(in, eol)
		env, cfgPath := configCLIWith(t, doc)

		// Reading does not touch the file.
		if out := runConfigCLI(t, env, "get", "locale"); !strings.Contains(out, "en") {
			t.Errorf("config get locale printed %q", out)
		}
		runConfigCLI(t, env, "get")
		if got := readCLIConfig(t, cfgPath); got != doc {
			t.Errorf("reading the file changed it:\n got: %q\nwant: %q", got, doc)
		}

		runConfigCLI(t, env, "set", "hudLocale=inherit")
		want := withCLIEOL("{ // file note\n  \"locale\": \"en\" // the locale\n,\n  \"hudLocale\": \"inherit\"\n} // end of file\n", eol)
		if got := readCLIConfig(t, cfgPath); got != want {
			t.Errorf("config set:\n got: %q\nwant: %q", got, want)
		}

		runConfigCLI(t, env, "unset", "hudLocale")
		want = withCLIEOL("{ // file note\n  \"locale\": \"en\" // the locale\n} // end of file\n", eol)
		if got := readCLIConfig(t, cfgPath); got != want {
			t.Errorf("config unset:\n got: %q\nwant: %q", got, want)
		}

		// A comment that is never closed is still an error, and nothing is written.
		broken := withCLIEOL("{\n  \"locale\": \"en\"\n} /* never closed", eol)
		if err := os.WriteFile(cfgPath, []byte(broken), 0o600); err != nil {
			t.Fatalf("write config.jsonc: %v", err)
		}
		if code := cliExitCode(t, env, "set", "hudLocale=inherit"); code == 0 {
			t.Errorf("config set on a document with an unterminated comment must fail")
		}
		if got := readCLIConfig(t, cfgPath); got != broken {
			t.Errorf("a refused config set changed the file:\n got: %q\nwant: %q", got, broken)
		}
	}
}

// TestConfigSetCreatesNestedSettingWithTheDocumentsLineEnding: a setting two levels deep that does
// not exist yet creates its parent objects, and in a CRLF file every line it adds ends with CRLF.
// Unsetting it again takes the objects it created with it: they hold neither a member nor a
// comment.
func TestConfigSetCreatesNestedSettingWithTheDocumentsLineEnding(t *testing.T) {
	for _, eol := range []string{"\n", "\r\n"} {
		in := withCLIEOL("{\n  \"locale\": \"en\" // keep\n}\n", eol)
		env, cfgPath := configCLIWith(t, in)

		runConfigCLI(t, env, "set", "layout.narrow.breakpoint=80")
		got := readCLIConfig(t, cfgPath)
		want := withCLIEOL("{\n  \"locale\": \"en\" // keep\n,\n  \"layout\": {\n    \"narrow\": {\n      \"breakpoint\": 80\n    }\n  }\n}\n", eol)
		if got != want {
			t.Errorf("config set:\n got: %q\nwant: %q", got, want)
		}
		if out := runConfigCLI(t, env, "get", "layout.narrow.breakpoint"); !strings.Contains(out, "80") {
			t.Errorf("config get layout.narrow.breakpoint printed %q", out)
		}
		runConfigCLI(t, env, "unset", "layout.narrow.breakpoint")
		want = withCLIEOL("{\n  \"locale\": \"en\" // keep\n}\n", eol)
		if got := readCLIConfig(t, cfgPath); got != want {
			t.Errorf("config unset:\n got: %q\nwant: %q", got, want)
		}
	}
}
