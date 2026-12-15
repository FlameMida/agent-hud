package cli_test

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/FlameMida/agent-hud/internal/adapter/inbound/cli"
	"github.com/FlameMida/agent-hud/internal/port"
)

func TestCLIDoctorFixJSONExitCodes(t *testing.T) {
	tmp := t.TempDir()
	cfgHome := filepath.Join(tmp, "cfg")
	cacheHome := filepath.Join(tmp, "cache")
	dataHome := filepath.Join(tmp, "data")
	wsDir := filepath.Join(tmp, "ws")
	if err := os.MkdirAll(wsDir, 0o700); err != nil {
		t.Fatal(err)
	}
	sockPath := newTestCLISocketPath(t, "ahfix")

	env := map[string]string{
		"HOME":                   tmp,
		"XDG_CONFIG_HOME":        cfgHome,
		"XDG_CACHE_HOME":         cacheHome,
		"XDG_DATA_HOME":          dataHome,
		"PI_CODING_AGENT_DIR":    filepath.Join(tmp, "pi-agent"),
		"CODEX_HOME":             filepath.Join(tmp, "codex-home"),
		"ANTIGRAVITY_HOOKS_PATH": filepath.Join(tmp, ".gemini", "config", "hooks.json"),
		"AGENT_HUD_SOCKET":       sockPath,
		"PWD":                    wsDir,
	}

	// Prepare an orphan temp file and an owned Agy statusLine missing hooks.
	cacheDir := filepath.Join(cacheHome, "agent-hud")
	if err := os.MkdirAll(cacheDir, 0o700); err != nil {
		t.Fatal(err)
	}
	orphanPath := filepath.Join(cacheDir, ".tmp-cli-orphan")
	if err := os.WriteFile(orphanPath, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	oldMod := time.Now().Add(-3 * time.Minute)
	if err := os.Chtimes(orphanPath, oldMod, oldMod); err != nil {
		t.Fatal(err)
	}

	agySettingsPath := filepath.Join(tmp, ".gemini", "antigravity-cli", "settings.json")
	if err := os.MkdirAll(filepath.Dir(agySettingsPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(agySettingsPath, []byte(`{"statusLine":{"type":"command","command":"/usr/local/bin/agent-hud render --host agy"}}`), 0o600); err != nil {
		t.Fatal(err)
	}

	// 1. doctor --fix --json succeeds with exit code 0 and structured port.RepairReport JSON.
	var out, errBuf bytes.Buffer
	code := cli.Run(context.Background(), []string{"doctor", "--fix", "--json"}, nil, &out, &errBuf, env)
	if code != 0 {
		t.Fatalf("doctor --fix --json exit = %d, want 0 (stdout=%s stderr=%s)", code, out.String(), errBuf.String())
	}
	var rep port.RepairReport
	if err := json.Unmarshal(out.Bytes(), &rep); err != nil {
		t.Fatalf("unmarshal RepairReport JSON: %v (raw=%s)", err, out.String())
	}
	if !rep.OK || !rep.PostReport.OK {
		t.Fatalf("expected RepairReport OK=true, got %+v", rep)
	}
	foundOrphanFixed := false
	foundAgyHooksFixed := false
	for _, a := range rep.Actions {
		if a.ID == "orphans.sweep" && a.Status == "fixed" {
			foundOrphanFixed = true
		}
		if a.ID == "host.agy.hooks" && a.Status == "fixed" {
			foundAgyHooksFixed = true
		}
	}
	if !foundOrphanFixed || !foundAgyHooksFixed {
		t.Fatalf("expected orphans.sweep and host.agy.hooks fixed, got %+v", rep.Actions)
	}

	// 2. Second run is idempotent -> exit 0 and every action is "skipped".
	out.Reset()
	errBuf.Reset()
	code = cli.Run(context.Background(), []string{"doctor", "--fix", "--json"}, nil, &out, &errBuf, env)
	if code != 0 {
		t.Fatalf("second doctor --fix --json exit = %d, want 0", code)
	}
	var rep2 port.RepairReport
	if err := json.Unmarshal(out.Bytes(), &rep2); err != nil {
		t.Fatalf("unmarshal second RepairReport: %v", err)
	}
	if !rep2.OK {
		t.Fatalf("expected second RepairReport OK=true, got %+v", rep2)
	}
	for _, a := range rep2.Actions {
		if a.Status != "skipped" {
			t.Fatalf("expected all actions skipped on second run, got %+v", a)
		}
	}

	// 3. Corrupt global config.jsonc with NO undo -> exit code 1, ok=false, corrupt original preserved.
	cfgDir := filepath.Join(cfgHome, "agent-hud")
	if err := os.MkdirAll(cfgDir, 0o700); err != nil {
		t.Fatal(err)
	}
	corruptRaw := `{ "preset": "full", BROKEN`
	cfgPath := filepath.Join(cfgDir, "config.jsonc")
	if err := os.WriteFile(cfgPath, []byte(corruptRaw), 0o600); err != nil {
		t.Fatal(err)
	}

	out.Reset()
	errBuf.Reset()
	code = cli.Run(context.Background(), []string{"doctor", "--fix", "--json"}, nil, &out, &errBuf, env)
	if code != 1 {
		t.Fatalf("doctor --fix --json with unrecoverable corrupt config exit = %d, want 1 (stdout=%s stderr=%s)", code, out.String(), errBuf.String())
	}
	var repFail port.RepairReport
	if err := json.Unmarshal(out.Bytes(), &repFail); err != nil {
		t.Fatalf("unmarshal failed RepairReport: %v", err)
	}
	if repFail.OK {
		t.Fatalf("expected repFail.OK=false, got %+v", repFail)
	}
	foundConfigFailed := false
	for _, a := range repFail.Actions {
		if a.ID == "config.recover" && a.Status == "failed" {
			foundConfigFailed = true
		}
	}
	if !foundConfigFailed {
		t.Fatalf("expected config.recover=failed, got %+v", repFail.Actions)
	}
	stillCorrupt, _ := os.ReadFile(cfgPath)
	if string(stillCorrupt) != corruptRaw {
		t.Fatalf("corrupt config modified despite failing repair: %q", string(stillCorrupt))
	}

	// 4. Provide valid config.undo.jsonc -> doctor --fix --host agy --json restores config, returns exit 0, scopes hosts to agy.
	if err := os.WriteFile(filepath.Join(cfgDir, "config.undo.jsonc"), []byte("{\"preset\":\"minimal\"}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	errBuf.Reset()
	code = cli.Run(context.Background(), []string{"doctor", "--fix", "--host", "agy", "--json"}, nil, &out, &errBuf, env)
	if code != 0 {
		t.Fatalf("doctor --fix with valid undo exit = %d, want 0 (stdout=%s stderr=%s)", code, out.String(), errBuf.String())
	}
	var repRecovered port.RepairReport
	if err := json.Unmarshal(out.Bytes(), &repRecovered); err != nil {
		t.Fatalf("unmarshal recovered RepairReport: %v", err)
	}
	if !repRecovered.OK || !repRecovered.PostReport.ConfigValid {
		t.Fatalf("expected OK=true ConfigValid=true, got %+v", repRecovered)
	}
	if len(repRecovered.PostReport.Hosts) != 1 || repRecovered.PostReport.Hosts[0].Host != "agy" {
		t.Fatalf("expected --host agy scoped postReport, got %+v", repRecovered.PostReport.Hosts)
	}

	// 5. Invalid --host returns exit 2.
	out.Reset()
	errBuf.Reset()
	code = cli.Run(context.Background(), []string{"doctor", "--fix", "--host", "unknown"}, nil, &out, &errBuf, env)
	if code != 2 {
		t.Fatalf("doctor --fix --host unknown exit = %d, want 2", code)
	}
	if !strings.Contains(errBuf.String(), "invalid host filter") {
		t.Fatalf("expected invalid host filter message, got %q", errBuf.String())
	}
}
