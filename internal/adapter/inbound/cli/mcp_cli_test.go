package cli_test

import (
	"bytes"
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"testing"

	"github.com/FlameMida/agent-hud/internal/adapter/inbound/cli"
)

func TestCLIMCPSubcommandSmokeAndBadArgs(t *testing.T) {
	tmp := t.TempDir()
	env := map[string]string{
		"HOME":              tmp,
		"XDG_CONFIG_HOME":   tmp + "/cfg",
		"XDG_CACHE_HOME":    tmp + "/cache",
		"XDG_DATA_HOME":     tmp + "/data",
		"PWD":               tmp,
		"AGENT_HUD_OFFLINE": "1",
	}

	// 1. Valid MCP stdio session via `agent-hud mcp`.
	in := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{}}`,
		`{"jsonrpc":"2.0","id":3,"method":"resources/read","params":{"uri":"ui://agent-hud/footer","_meta":{"com.openai/codex-statusline-state":{"app":{"cli_version":"0.174.0"},"thread":{"id":"cli-1","agent":{"state":"ready"},"model":{"display_name":"GPT-5.4","provider":"openai"},"workspace":{"cwd":` + strconv.Quote(tmp) + `}}}}}}`,
	}, "\n") + "\n"

	var stdout, stderr bytes.Buffer
	code := cli.Run(context.Background(), []string{"mcp"}, strings.NewReader(in), &stdout, &stderr, env)
	if code != 0 {
		t.Fatalf("cli mcp exit = %d, want 0; stderr=%s", code, stderr.String())
	}
	lines := strings.Split(strings.TrimSpace(stdout.String()), "\n")
	if len(lines) != 3 {
		t.Fatalf("cli mcp stdout lines = %d, want 3; out:\n%s", len(lines), stdout.String())
	}
	for i, l := range lines {
		var m map[string]any
		if err := json.Unmarshal([]byte(l), &m); err != nil {
			t.Fatalf("line %d invalid JSON: %q (%v)", i, l, err)
		}
	}

	// 2. Unknown flag returns exit 2.
	stdout.Reset()
	stderr.Reset()
	code = cli.Run(context.Background(), []string{"mcp", "--unknown-flag"}, strings.NewReader(""), &stdout, &stderr, env)
	if code != 2 {
		t.Fatalf("cli mcp --unknown-flag exit = %d, want 2", code)
	}
}
