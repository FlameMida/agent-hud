package cli_test

import (
	"bytes"
	"context"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/rivo/uniseg"

	"github.com/FlameMida/agent-hud/internal/adapter/inbound/cli"
)

var piAnsiRe = regexp.MustCompile(`\x1b\[[0-9;]*[a-zA-Z]|\x1b\]8;;[^\x07]*\x07`)

func TestCLIRenderHostPiEndToEnd(t *testing.T) {
	tmp := t.TempDir()
	env := map[string]string{
		"HOME":            tmp,
		"XDG_CONFIG_HOME": tmp + "/cfg",
		"XDG_CACHE_HOME":  tmp + "/cache",
		"XDG_DATA_HOME":   tmp + "/data",
		"PWD":             tmp,
	}

	payload := `{
		"session_id": "pi-e2e-1",
		"cwd": ` + strconv.Quote(tmp) + `,
		"terminal_width": 100,
		"status": {"state": "working"},
		"model": {"provider": "anthropic", "id": "claude-sonnet-4-5", "display_name": "Sonnet 4.5", "thinking_level": "high"},
		"context": {"used_tokens": 100000, "max_tokens": 1000000, "used_percentage": 10},
		"rate_limit_status": 200,
		"rate_limit_headers": {"anthropic-ratelimit-unified-5h-utilization": "0.75"},
		"tools": [{"name": "bash", "target": "go test", "running": true, "duration_ms": 500}]
	}`

	var out, errBuf bytes.Buffer
	code := cli.NewDefaultRunner(env).Run(
		context.Background(),
		[]string{"render", "--host", "pi", "--width", "100"},
		strings.NewReader(payload),
		&out,
		&errBuf,
		env,
	)
	if code != 0 {
		t.Fatalf("render --host pi exit code = %d, want 0 (stderr=%q)", code, errBuf.String())
	}
	plain := piAnsiRe.ReplaceAllString(out.String(), "")
	for _, want := range []string{"Sonnet 4.5", "10%", "75%", "bash"} {
		if !strings.Contains(plain, want) {
			t.Fatalf("render --host pi output missing %q:\n%s", want, plain)
		}
	}
	for i, line := range strings.Split(strings.TrimRight(plain, "\n"), "\n") {
		if w := uniseg.StringWidth(line); w > 100 {
			t.Fatalf("line %d width %d exceeds 100: %q", i, w, line)
		}
	}
}
