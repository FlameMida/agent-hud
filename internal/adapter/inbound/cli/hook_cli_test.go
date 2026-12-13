package cli_test

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/FlameMida/agent-hud/internal/adapter/inbound/cli"
)

func TestHookCLIOversizedMalformedAndBadArgsAlwaysExitZero(t *testing.T) {
	env := map[string]string{
		"XDG_CACHE_HOME": t.TempDir(),
	}

	cases := []struct {
		name     string
		args     []string
		stdin    string
		wantJSON string
	}{
		{
			name:     "oversized 300KiB stdin rejected without crashing",
			args:     []string{"hook", "--host", "agy", "--event", "pre-tool"},
			stdin:    `{"conversationId":"big","pad":"` + strings.Repeat("x", 300*1024) + `"}`,
			wantJSON: `{"decision":"allow"}`,
		},
		{
			name:     "truncated malformed JSON",
			args:     []string{"hook", "--host", "claude", "--event", "post-tool"},
			stdin:    `{"session_id":"broken`,
			wantJSON: `{}`,
		},
		{
			name:     "unknown event",
			args:     []string{"hook", "--host", "agy", "--event", "unknown-future-event"},
			stdin:    `{"conversationId":"c1"}`,
			wantJSON: `{}`,
		},
		{
			name:     "missing required flags",
			args:     []string{"hook"},
			stdin:    `{}`,
			wantJSON: `{}`,
		},
		{
			name:     "invalid unknown flag",
			args:     []string{"hook", "--bogus-flag"},
			stdin:    `{}`,
			wantJSON: `{}`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var out, errBuf bytes.Buffer
			code := cli.Run(context.Background(), tc.args, strings.NewReader(tc.stdin), &out, &errBuf, env)
			if code != 0 {
				t.Fatalf("hook CLI exit code = %d, want 0 (stderr=%q)", code, errBuf.String())
			}
			rawOut := out.String()
			lines := strings.Split(strings.TrimSuffix(rawOut, "\n"), "\n")
			if len(lines) != 1 || !strings.HasSuffix(rawOut, "\n") {
				t.Fatalf("expected exactly 1 newline-terminated JSON line, got %q", rawOut)
			}
			var parsed map[string]any
			if err := json.Unmarshal([]byte(lines[0]), &parsed); err != nil {
				t.Fatalf("stdout is not valid JSON (%v): %q", err, rawOut)
			}
			if lines[0] != tc.wantJSON {
				t.Errorf("stdout = %q, want %q", lines[0], tc.wantJSON)
			}
		})
	}
}
