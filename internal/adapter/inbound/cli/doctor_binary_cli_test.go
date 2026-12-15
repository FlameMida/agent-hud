package cli_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/FlameMida/agent-hud/internal/adapter/inbound/cli"
	"github.com/FlameMida/agent-hud/internal/app"
	"github.com/FlameMida/agent-hud/internal/port"
)

type fakeSecretSettingsStore struct{}

func (f fakeSecretSettingsStore) Wire(host, binaryPath string, replace bool) (port.WireResult, error) {
	return port.WireResult{}, errors.New("not used")
}

func (f fakeSecretSettingsStore) WireWithOptions(host, binaryPath string, opts port.WireOptions) (port.WireResult, error) {
	return port.WireResult{}, errors.New("pi wire failed at /Users/alice@example.com/pi-pkg token=sk-cli-secret-999 agy-0123456789ab")
}

func (f fakeSecretSettingsStore) Unwire(host string) (port.UnwireResult, error) {
	return port.UnwireResult{}, errors.New("not used")
}

func (f fakeSecretSettingsStore) Inspect(host string) (port.HostWireStatus, error) {
	if host == "pi" {
		return port.HostWireStatus{
			Host:          "pi",
			Detected:      true,
			Wired:         false,
			Ownership:     "owned",
			SettingsPath:  "/Users/alice@example.com/.pi/agent/settings.json",
			StatusMessage: "missing package /Users/alice@example.com/pi-pkg",
		}, nil
	}
	return port.HostWireStatus{Host: host}, nil
}

func TestDoctorAndDoctorFixJSONRedactionExplicitBooleansAndErrorEnvelope(t *testing.T) {
	tmp := t.TempDir()
	wsDir := filepath.Join(tmp, "ws")
	if err := os.MkdirAll(wsDir, 0o700); err != nil {
		t.Fatal(err)
	}
	env := map[string]string{
		"HOME":                       tmp,
		"XDG_CONFIG_HOME":            filepath.Join(tmp, "cfg"),
		"XDG_CACHE_HOME":             filepath.Join(tmp, "cache"),
		"XDG_DATA_HOME":              filepath.Join(tmp, "data"),
		"CLAUDE_CONFIG_DIR":          filepath.Join(tmp, "claude"),
		"ANTIGRAVITY_CLI_CONFIG_DIR": filepath.Join(tmp, "agy"),
		"ANTIGRAVITY_HOOKS_PATH":     filepath.Join(tmp, "agy-hooks", "hooks.json"),
		"ANTIGRAVITY_SKILLS_DIR":     filepath.Join(tmp, "agy-skills"),
		"CODEX_HOME":                 filepath.Join(tmp, "codex"),
		"PI_CODING_AGENT_DIR":        filepath.Join(tmp, "pi"),
		"AGENT_HUD_SOCKET":           newTestCLISocketPath(t, "ahdoc"),
		"SHELL":                      "/bin/zsh",
		"PATH":                       "/usr/bin:/bin",
		"PWD":                        wsDir,
	}

	// 1. doctor --host all --json outputs binary status, explicit boolean keys, and non-null securityWarnings.
	var out, errBuf bytes.Buffer
	code := cli.Run(context.Background(), []string{"doctor", "--host", "all", "--cwd", wsDir, "--json"}, nil, &out, &errBuf, env)
	if code != 0 {
		t.Fatalf("doctor --host all --json exit = %d, want 0 (stdout=%s stderr=%s)", code, out.String(), errBuf.String())
	}
	var rawDoc map[string]any
	if err := json.Unmarshal(out.Bytes(), &rawDoc); err != nil {
		t.Fatalf("unmarshal doctor JSON: %v (raw=%s)", err, out.String())
	}
	binVal, ok := rawDoc["binary"].(map[string]any)
	if !ok || binVal == nil {
		t.Fatalf("doctor JSON missing binary field: %s", out.String())
	}
	for _, k := range []string{"stablePath", "stableExists", "inPath", "stableDirInPath", "pathShadowed", "shell"} {
		if _, exists := binVal[k]; !exists {
			t.Fatalf("doctor binary missing key %q: %v", k, binVal)
		}
	}
	if sw, ok := rawDoc["securityWarnings"].([]any); !ok || sw == nil {
		t.Fatalf("doctor securityWarnings = %#v, want non-nil array", rawDoc["securityWarnings"])
	}
	hosts, ok := rawDoc["hosts"].([]any)
	if !ok || len(hosts) != 4 {
		t.Fatalf("doctor hosts len = %d, want 4", len(hosts))
	}
	for _, item := range hosts {
		hm := item.(map[string]any)
		for _, bk := range []string{"foreignOwner", "hooksWired", "wireStatePresent", "wireStateDrift"} {
			if _, exists := hm[bk]; !exists {
				t.Fatalf("doctor host %v missing explicit boolean key %q", hm["host"], bk)
			}
		}
	}

	// 2. doctor --fix --json redacts sensitive tokens, emails, and Pi package paths (including outer actions[].message).
	fakeStore := fakeSecretSettingsStore{}
	docSvc := app.NewDoctorService("1.0.0", nil, nil, fakeStore)
	repSvc := app.NewRepairService("1.0.0", "/usr/local/bin/agent-hud", nil, fakeStore, docSvc, nil, nil)
	runner := cli.NewRunner(cli.Deps{
		Doctor: docSvc,
		Repair: repSvc,
	})
	out.Reset()
	errBuf.Reset()
	code = runner.Run(context.Background(), []string{"doctor", "--fix", "--host", "pi", "--json"}, nil, &out, &errBuf, env)
	if code != 1 {
		t.Fatalf("doctor --fix --json expected exit 1 on failed repair, got %d (stdout=%s stderr=%s)", code, out.String(), errBuf.String())
	}
	rawFixStr := out.String()
	for _, secret := range []string{"alice@example.com", "sk-cli-secret-999", "agy-0123456789ab"} {
		if strings.Contains(rawFixStr, secret) {
			t.Fatalf("doctor --fix --json leaked %q in output: %s", secret, rawFixStr)
		}
	}
	var rawFix map[string]any
	if err := json.Unmarshal(out.Bytes(), &rawFix); err != nil {
		t.Fatalf("unmarshal repair JSON: %v (raw=%s)", err, rawFixStr)
	}

	// 3. doctor --bad-flag --json exits 2, stdout is single-line JSON error envelope, stderr is empty.
	out.Reset()
	errBuf.Reset()
	code = cli.Run(context.Background(), []string{"doctor", "--bad-flag", "--json"}, nil, &out, &errBuf, env)
	if code != 2 {
		t.Fatalf("doctor --bad-flag --json exit = %d, want 2 (stdout=%q stderr=%q)", code, out.String(), errBuf.String())
	}
	if errBuf.Len() != 0 {
		t.Fatalf("doctor --bad-flag --json stderr = %q, want empty", errBuf.String())
	}
	trimmedOut := strings.TrimSuffix(out.String(), "\n")
	if trimmedOut == "" || strings.Contains(trimmedOut, "\n") {
		t.Fatalf("doctor --bad-flag --json stdout is not single-line JSON: %q", out.String())
	}
	var envObj map[string]any
	if err := json.Unmarshal([]byte(trimmedOut), &envObj); err != nil {
		t.Fatalf("unmarshal error envelope: %v (raw=%q)", err, trimmedOut)
	}
	if envObj["ok"] != false || envObj["errorCode"] != "invalid_args" {
		t.Fatalf("unexpected error envelope: %v", envObj)
	}
	if msg, _ := envObj["error"].(string); msg == "" {
		t.Fatalf("error envelope missing message: %v", envObj)
	}
}
