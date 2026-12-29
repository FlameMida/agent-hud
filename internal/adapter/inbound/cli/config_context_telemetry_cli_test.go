package cli_test

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/FlameMida/agent-hud/internal/adapter/inbound/cli"
)

func TestCLIConfigContextBudgetModeAndAgyLocalDbRoundTrip(t *testing.T) {
	tmp := t.TempDir()
	cfgDir := filepath.Join(tmp, "cfg")
	env := map[string]string{
		"HOME":            tmp,
		"XDG_CONFIG_HOME": cfgDir,
		"XDG_CACHE_HOME":  filepath.Join(tmp, "cache"),
		"XDG_DATA_HOME":   filepath.Join(tmp, "data"),
	}
	runCLI := func(stdin string, args ...string) (int, string, string) {
		var stdout, stderr bytes.Buffer
		code := cli.Run(context.Background(), args, strings.NewReader(stdin), &stdout, &stderr, env)
		return code, strings.TrimSpace(stdout.String()), strings.TrimSpace(stderr.String())
	}

	// 1. Defaults via config get.
	code, out, errOut := runCLI("", "config", "get", "context.budgetMode")
	if code != 0 || out != "autoCompact" {
		t.Fatalf("default config get context.budgetMode = (code=%d out=%q err=%q), want (0, autoCompact)", code, out, errOut)
	}
	code, out, errOut = runCLI("", "config", "get", "behavior.agyLocalDb")
	if code != 0 || out != "true" {
		t.Fatalf("default config get behavior.agyLocalDb = (code=%d out=%q err=%q), want (0, true)", code, out, errOut)
	}

	// 2. config set & unset round-trip (root + hostOverrides).
	code, _, errOut = runCLI("", "config", "set", "context.budgetMode=physical", "behavior.agyLocalDb=false")
	if code != 0 {
		t.Fatalf("config set failed: code=%d err=%q", code, errOut)
	}
	code, out, errOut = runCLI("", "config", "get", "context.budgetMode")
	if code != 0 || out != "physical" {
		t.Fatalf("after set, config get context.budgetMode = (%d, %q, %q), want physical", code, out, errOut)
	}
	code, out, errOut = runCLI("", "config", "get", "behavior.agyLocalDb")
	if code != 0 || out != "false" {
		t.Fatalf("after set, config get behavior.agyLocalDb = (%d, %q, %q), want false", code, out, errOut)
	}

	code, _, errOut = runCLI("", "config", "set", "hostOverrides.claude.context.budgetMode=autoCompact", "hostOverrides.agy.behavior.agyLocalDb=false")
	if code != 0 {
		t.Fatalf("config set hostOverrides failed: code=%d err=%q", code, errOut)
	}
	cfgPath := filepath.Join(cfgDir, "agent-hud", "config.jsonc")
	rawBytes, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatalf("read config.jsonc: %v", err)
	}
	if !strings.Contains(string(rawBytes), `"budgetMode": "autoCompact"`) || !strings.Contains(string(rawBytes), `"agyLocalDb": false`) {
		t.Fatalf("hostOverrides not preserved on disk:\n%s", string(rawBytes))
	}

	// 3. Invalid values rejected with non-zero exit code.
	for _, bad := range []string{"context.budgetMode=hardLimit", "behavior.agyLocalDb=maybe"} {
		code, _, _ = runCLI("", "config", "set", bad)
		if code == 0 {
			t.Fatalf("config set %s unexpectedly succeeded", bad)
		}
	}

	// 4. config apply --patch-json & --patch-stdin.
	patchJSON := `{"set":{"context.budgetMode":"autoCompact","behavior.agyLocalDb":true}}`
	code, out, errOut = runCLI("", "config", "apply", "--patch-json", patchJSON, "--json")
	if code != 0 {
		t.Fatalf("config apply --patch-json failed: code=%d out=%q err=%q", code, out, errOut)
	}
	var applyRes struct {
		OK bool `json:"ok"`
	}
	if err := json.Unmarshal([]byte(out), &applyRes); err != nil || !applyRes.OK {
		t.Fatalf("unexpected apply JSON: err=%v out=%q", err, out)
	}
	code, out, errOut = runCLI(`{"set":{"context.budgetMode":"physical","behavior.agyLocalDb":false}}`, "config", "apply", "--patch-stdin", "--json")
	if code != 0 {
		t.Fatalf("config apply --patch-stdin failed: code=%d out=%q err=%q", code, out, errOut)
	}
	code, out, _ = runCLI("", "config", "get", "context.budgetMode")
	if code != 0 || out != "physical" {
		t.Fatalf("after --patch-stdin, context.budgetMode = (%d, %q), want physical", code, out)
	}
	code, out, _ = runCLI("", "config", "get", "behavior.agyLocalDb")
	if code != 0 || out != "false" {
		t.Fatalf("after --patch-stdin, behavior.agyLocalDb = (%d, %q), want false", code, out)
	}

	// Invalid JSON patch rejected with non-zero exit code.
	code, _, _ = runCLI("", "config", "apply", "--patch-json", `{"set":{"context.budgetMode":"bogus"}}`, "--json")
	if code == 0 {
		t.Fatalf("invalid --patch-json budgetMode unexpectedly succeeded")
	}
	code, _, _ = runCLI("", "config", "apply", "--patch-json", `{"set":{"behavior.agyLocalDb":null}}`, "--json")
	if code == 0 {
		t.Fatalf("null --patch-json agyLocalDb unexpectedly succeeded")
	}

	// 5. config unset restores defaults.
	code, _, errOut = runCLI("", "config", "unset", "context.budgetMode", "behavior.agyLocalDb")
	if code != 0 {
		t.Fatalf("config unset failed: code=%d err=%q", code, errOut)
	}
	code, out, _ = runCLI("", "config", "get", "context.budgetMode")
	if code != 0 || out != "autoCompact" {
		t.Fatalf("after unset, context.budgetMode = (%d, %q), want autoCompact", code, out)
	}
	code, out, _ = runCLI("", "config", "get", "behavior.agyLocalDb")
	if code != 0 || out != "true" {
		t.Fatalf("after unset, behavior.agyLocalDb = (%d, %q), want true", code, out)
	}
}
