package cli_test

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/rivo/uniseg"

	"github.com/FlameMida/agent-hud/internal/adapter/inbound/cli"
)

func TestPreviewPresetsAndInvalidFlagExitCode(t *testing.T) {
	cases := []struct {
		name      string
		preset    string
		width     string
		wantLines int // default paddingTop=0 (no leading blank line)
		maxWidth  int
	}{
		{name: "full wide 120", preset: "full", width: "120", wantLines: 3, maxWidth: 120},
		{name: "full narrow 80", preset: "full", width: "80", wantLines: 3, maxWidth: 80},
		{name: "compact wide 120", preset: "compact", width: "120", wantLines: 2, maxWidth: 120},
		{name: "minimal wide 120", preset: "minimal", width: "120", wantLines: 1, maxWidth: 120},
		{name: "zen wide 120", preset: "zen", width: "120", wantLines: 1, maxWidth: 120},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			code := cli.Run(
				context.Background(),
				[]string{"preview", "--preset", tc.preset, "--width", tc.width},
				strings.NewReader(""),
				&stdout,
				&stderr,
				map[string]string{},
			)
			if code != 0 {
				t.Fatalf("expected exit code 0 for preset %s, got %d (stderr=%q)", tc.preset, code, stderr.String())
			}
			out := strings.TrimRight(stdout.String(), "\n")
			if out == "" {
				t.Fatalf("expected non-empty preview output for preset %s", tc.preset)
			}
			lines := strings.Split(out, "\n")
			if len(lines) != tc.wantLines || strings.TrimSpace(stripANSI(lines[0])) == "" {
				t.Errorf("preset %s at width %s: got %d lines (first=%q), want %d non-blank lines\noutput:\n%s", tc.preset, tc.width, len(lines), lines[0], tc.wantLines, stripANSI(out))
			}
			for i, line := range lines {
				w := uniseg.StringWidth(stripANSI(line))
				if w > tc.maxWidth {
					t.Errorf("line %d width %d exceeds %d: %q", i, w, tc.maxWidth, stripANSI(line))
				}
			}
		})
	}

	t.Run("unknown preset returns exit code 2", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		code := cli.Run(
			context.Background(),
			[]string{"preview", "--preset", "unknown"},
			strings.NewReader(""),
			&stdout,
			&stderr,
			map[string]string{},
		)
		if code != 2 {
			t.Fatalf("expected exit code 2 for unknown preset, got %d (stdout=%q stderr=%q)", code, stdout.String(), stderr.String())
		}
	})
}

func TestPreviewCLIThemeFlagValidAndInvalidExit2(t *testing.T) {
	tmp := t.TempDir()
	env := map[string]string{
		"HOME":            tmp,
		"XDG_CONFIG_HOME": tmp,
		"XDG_CACHE_HOME":  tmp,
	}

	t.Run("tokyo-night ANSI preview exits 0 with tokyo-night palette", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		code := cli.Run(
			context.Background(),
			[]string{"preview", "--theme", "tokyo-night", "--width", "120"},
			strings.NewReader(""),
			&stdout,
			&stderr,
			env,
		)
		if code != 0 {
			t.Fatalf("preview --theme tokyo-night exit=%d, want 0 (stderr=%q)", code, stderr.String())
		}
		out := stdout.String()
		// tokyo-night distinct colors: Separator #3b4261 (59;66;97), Number #c0caf5 (192;202;245), Project #7dcfff (125;207;255).
		if !strings.Contains(out, "59;66;97") || !strings.Contains(out, "192;202;245") {
			t.Fatalf("expected tokyo-night ANSI TrueColor palette (59;66;97 and 192;202;245), got %q", out)
		}
	})

	t.Run("tokyo-night Codex UiTree preview exits 0 with explicit hex colors", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		code := cli.Run(
			context.Background(),
			[]string{"preview", "--theme", "tokyo-night", "--host", "codex", "--format", "uitree"},
			strings.NewReader(""),
			&stdout,
			&stderr,
			env,
		)
		if code != 0 {
			t.Fatalf("preview --theme tokyo-night --host codex --format uitree exit=%d, want 0 (stderr=%q)", code, stderr.String())
		}
		out := stdout.String()
		if !strings.Contains(out, `"#3B4261"`) || !strings.Contains(out, `"#C0CAF5"`) {
			t.Fatalf("expected tokyo-night UiTree explicit hex palette (#3B4261 and #C0CAF5), got: %s", out)
		}
	})

	t.Run("invalid theme exits 2", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		code := cli.Run(
			context.Background(),
			[]string{"preview", "--theme", "invalid"},
			strings.NewReader(""),
			&stdout,
			&stderr,
			env,
		)
		if code != 2 {
			t.Fatalf("preview --theme invalid exit=%d, want 2 (stdout=%q stderr=%q)", code, stdout.String(), stderr.String())
		}
	})
}
