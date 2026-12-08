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
		wantLines int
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
			if tc.maxWidth >= 100 && len(lines) != tc.wantLines {
				t.Errorf("preset %s at width %s: got %d lines, want %d\noutput:\n%s", tc.preset, tc.width, len(lines), tc.wantLines, stripANSI(out))
			}
			if tc.maxWidth < 100 && len(lines) < tc.wantLines {
				t.Errorf("preset %s at narrow width %s: got %d lines, want >= %d", tc.preset, tc.width, len(lines), tc.wantLines)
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
