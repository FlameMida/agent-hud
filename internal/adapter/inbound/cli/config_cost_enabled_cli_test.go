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

func TestConfigCostEnabledCLI(t *testing.T) {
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

	// 1. Default config get cost.enabled returns false.
	code, out, errOut := runCLI("", "config", "get", "cost.enabled")
	if code != 0 || out != "false" {
		t.Fatalf("default config get cost.enabled = (code=%d out=%q err=%q), want (0, \"false\")", code, out, errOut)
	}

	// 2. config set cost.enabled=true & hostOverrides.pi.cost.enabled=false round-trip.
	code, _, errOut = runCLI("", "config", "set", "cost.enabled=true")
	if code != 0 {
		t.Fatalf("config set cost.enabled=true failed: code=%d err=%q", code, errOut)
	}
	code, out, errOut = runCLI("", "config", "get", "cost.enabled")
	if code != 0 || out != "true" {
		t.Fatalf("after set true, config get cost.enabled = (code=%d out=%q err=%q), want (0, \"true\")", code, out, errOut)
	}

	code, _, errOut = runCLI("", "config", "set", "hostOverrides.pi.cost.enabled=false")
	if code != 0 {
		t.Fatalf("config set hostOverrides.pi.cost.enabled=false failed: code=%d err=%q", code, errOut)
	}
	cfgPath := filepath.Join(cfgDir, "agent-hud", "config.jsonc")
	rawBytes, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatalf("read config.jsonc: %v", err)
	}
	if !strings.Contains(string(rawBytes), `"pi"`) || !strings.Contains(string(rawBytes), `"enabled": false`) {
		t.Fatalf("hostOverrides.pi.cost.enabled=false not preserved on disk:\n%s", string(rawBytes))
	}

	// 3. Invalid value rejected with exit code 2.
	code, _, _ = runCLI("", "config", "set", "cost.enabled=maybe")
	if code == 0 {
		t.Fatalf("config set cost.enabled=maybe unexpectedly succeeded")
	}

	// 4. Native JSON patch via --patch-json with --dry-run, then real apply, then --patch-stdin.
	patchDoc := `{"set":{"cost.enabled":true,"hostOverrides.pi.cost.enabled":false}}`
	code, out, errOut = runCLI("", "config", "apply", "--patch-json", patchDoc, "--dry-run", "--json")
	if code != 0 {
		t.Fatalf("config apply --patch-json --dry-run failed: code=%d out=%q err=%q", code, out, errOut)
	}
	var dryRes struct {
		OK     bool `json:"ok"`
		DryRun bool `json:"dryRun"`
	}
	if err := json.Unmarshal([]byte(out), &dryRes); err != nil || !dryRes.OK || !dryRes.DryRun {
		t.Fatalf("unexpected dry-run JSON: err=%v out=%q", err, out)
	}

	code, out, errOut = runCLI("", "config", "apply", "--patch-json", patchDoc, "--json")
	if code != 0 {
		t.Fatalf("config apply --patch-json failed: code=%d out=%q err=%q", code, out, errOut)
	}

	code, out, errOut = runCLI(`{"set":{"cost.enabled":false}}`, "config", "apply", "--patch-stdin", "--json")
	if code != 0 {
		t.Fatalf("config apply --patch-stdin failed: code=%d out=%q err=%q", code, out, errOut)
	}
	code, out, errOut = runCLI("", "config", "get", "cost.enabled")
	if code != 0 || out != "false" {
		t.Fatalf("after --patch-stdin false, config get cost.enabled = (code=%d out=%q err=%q), want (0, \"false\")", code, out, errOut)
	}

	// 5. Undo restores cost.enabled=true, then unset removes it back to default false.
	code, _, errOut = runCLI("", "config", "undo")
	if code != 0 {
		t.Fatalf("config undo failed: code=%d err=%q", code, errOut)
	}
	code, out, errOut = runCLI("", "config", "get", "cost.enabled")
	if code != 0 || out != "true" {
		t.Fatalf("after undo, config get cost.enabled = (code=%d out=%q err=%q), want (0, \"true\")", code, out, errOut)
	}

	code, _, errOut = runCLI("", "config", "unset", "cost.enabled")
	if code != 0 {
		t.Fatalf("config unset cost.enabled failed: code=%d err=%q", code, errOut)
	}
	code, out, errOut = runCLI("", "config", "get", "cost.enabled")
	if code != 0 || out != "false" {
		t.Fatalf("after unset, config get cost.enabled = (code=%d out=%q err=%q), want (0, \"false\")", code, out, errOut)
	}
}
