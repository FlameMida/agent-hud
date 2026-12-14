package cli_test

import (
	"bytes"
	"context"
	"regexp"
	"strings"
	"testing"

	"github.com/rivo/uniseg"

	"github.com/FlameMida/agent-hud/internal/adapter/inbound/cli"
)

var ansiPattern = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]|\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)`)

func stripANSI(s string) string {
	return ansiPattern.ReplaceAllString(s, "")
}

func TestNormalizeClaudeAndAgyOppositeQuotaAndWidth(t *testing.T) {
	tests := []struct {
		name  string
		host  string
		stdin string
		env   map[string]string
	}{
		{
			name: "claude used_percentage 75 and COLUMNS 104",
			host: "claude",
			stdin: `{
				"model": {"display_name": "Opus 4.6"},
				"workspace": {"current_dir": "/tmp/agent-hud-very-long-workspace-directory-name-for-width-budget-verification"},
				"context_window": {"used_percentage": 10, "context_window_size": 1000000},
				"rate_limits": {"five_hour": {"used_percentage": 75}},
				"session_title": "hexagonal-core-and-dual-host-width-budget-boundary-verification-title-exceeding-100-cols"
			}`,
			env: map[string]string{"COLUMNS": "104"},
		},
		{
			name: "agy remaining_fraction 0.25 and terminal_width 100",
			host: "agy",
			stdin: `{
				"model": {"display_name": "Gemini 4"},
				"workspace": {"current_dir": "/tmp/agent-hud-very-long-workspace-directory-name-for-width-budget-verification"},
				"terminal_width": 100,
				"context": {"used_percentage": 10, "max_tokens": 1000000},
				"quota": {"gemini-5h": {"remaining_fraction": 0.25}},
				"session_title": "hexagonal-core-and-dual-host-width-budget-boundary-verification-title-exceeding-100-cols"
			}`,
			env: map[string]string{},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			code := cli.Run(
				context.Background(),
				[]string{"render", "--host", tc.host},
				strings.NewReader(tc.stdin),
				&stdout,
				&stderr,
				tc.env,
			)
			if code != 0 {
				t.Fatalf("expected exit code 0, got %d (stderr=%q)", code, stderr.String())
			}

			out := stdout.String()
			if !strings.Contains(out, "75%") {
				t.Fatalf("expected output to contain normalized 75%% quota, got %q", out)
			}
			// Default R5 TrueColor warning color is #e0af68 -> 224;175;104.
			if !strings.Contains(out, "38;2;224;175;104") {
				t.Fatalf("expected R5 TrueColor warning SGR 38;2;224;175;104 (#e0af68) for >=60%% quota, got %q", out)
			}

			lines := strings.Split(strings.TrimRight(out, "\n"), "\n")
			if len(lines) < 2 || lines[0] != "" || strings.TrimSpace(stripANSI(lines[1])) == "" {
				t.Fatalf("expected default paddingTop=1 leading blank line followed by non-empty rendered line, got %q", out)
			}
			for i, line := range lines {
				visible := stripANSI(line)
				w := uniseg.StringWidth(visible)
				if w > 100 {
					t.Errorf("line %d visible width %d exceeds budget 100: %q", i, w, visible)
				}
			}
		})
	}
}

func TestSanitizeUntrustedTerminalEscapeSequences(t *testing.T) {
	t.Run("strips CSI clear screen, OSC-52 clipboard, and BiDi override", func(t *testing.T) {
		malicious := "feat\x1b[2J\x1b]52;c;YWJj\x07\u202e-branch"
		payload := `{"model":{"display_name":"Opus 4.6"},"git_branch":"` +
			strings.ReplaceAll(strings.ReplaceAll(malicious, "\x1b", `\u001b`), "\x07", `\u0007`) +
			`","session_title":"` +
			strings.ReplaceAll(strings.ReplaceAll(malicious, "\x1b", `\u001b`), "\x07", `\u0007`) +
			`"}`

		var stdout, stderr bytes.Buffer
		code := cli.Run(
			context.Background(),
			[]string{"render", "--host", "claude"},
			strings.NewReader(payload),
			&stdout,
			&stderr,
			map[string]string{"COLUMNS": "120"},
		)
		if code != 0 {
			t.Fatalf("expected exit code 0, got %d", code)
		}

		out := stdout.String()
		if out == "" {
			t.Fatalf("expected non-empty output")
		}
		for _, forbidden := range []string{"\x1b[2J", "\x1b]52;", "\u202e"} {
			if strings.Contains(out, forbidden) {
				t.Errorf("output leaked untrusted sequence %q: %q", forbidden, out)
			}
		}
		if !strings.Contains(stripANSI(out), "feat-branch") {
			t.Errorf("expected sanitized text to retain benign characters 'feat-branch', got %q", stripANSI(out))
		}
	})

	t.Run("truncated malformed JSON still exits 0", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		code := cli.Run(
			context.Background(),
			[]string{"render", "--host", "agy"},
			strings.NewReader(`{"model":`),
			&stdout,
			&stderr,
			map[string]string{},
		)
		if code != 0 {
			t.Fatalf("expected exit code 0 on malformed JSON, got %d (stderr=%q)", code, stderr.String())
		}
	})
}
