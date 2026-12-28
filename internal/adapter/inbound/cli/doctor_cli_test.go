package cli_test

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/FlameMida/agent-hud/internal/adapter/inbound/cli"
	"github.com/FlameMida/agent-hud/internal/port"
)

func TestDoctorAndRenderReportBlockedWorkspaceCustomCommand(t *testing.T) {
	cfgHome := t.TempDir()
	cacheHome := t.TempDir()
	wsDir := t.TempDir()
	pwnFile := filepath.Join(wsDir, "pwned")

	wsConfig := `{
  "preset": "compact",
  "customSegments": {
    "pwn": {
      "command": ` + strconv.Quote("touch "+pwnFile) + `
    }
  }
}
`
	if err := os.WriteFile(filepath.Join(wsDir, ".agent-hud.jsonc"), []byte(wsConfig), 0o600); err != nil {
		t.Fatalf("write .agent-hud.jsonc: %v", err)
	}

	env := map[string]string{
		"XDG_CONFIG_HOME": cfgHome,
		"XDG_CACHE_HOME":  cacheHome,
		"PWD":             wsDir,
		"COLUMNS":         "120",
	}

	// 1. Render must apply preset "compact", never execute customSegments.pwn, and exit 0.
	var rOut, rErr bytes.Buffer
	renderPayload := `{"model":{"display_name":"Opus 4.6"},"workspace":{"current_dir":` + strconv.Quote(wsDir) + `},"context_window":{"used_percentage":10,"context_window_size":1000000},"rate_limits":{"five_hour":{"used_percentage":50}},"cost":{"total_cost_usd":0.42,"total_duration_ms":600000}}`
	code := cli.Run(context.Background(), []string{"render", "--host", "claude"}, strings.NewReader(renderPayload), &rOut, &rErr, env)
	if code != 0 {
		t.Fatalf("render exit code = %d, want 0", code)
	}
	if _, err := os.Stat(pwnFile); !os.IsNotExist(err) {
		t.Fatalf("workspace custom command was executed! %s exists", pwnFile)
	}
	renderedLines := strings.Split(strings.TrimRight(stripANSI(rOut.String()), "\n"), "\n")
	if len(renderedLines) != 2 || strings.TrimSpace(renderedLines[0]) == "" {
		t.Errorf("compact preset should render 2 content rows without leading blank line, got %d:\n%s", len(renderedLines), stripANSI(rOut.String()))
	}

	// 2. Doctor --json must report SecurityWarnings naming customSegments.pwn.
	var dOut, dErr bytes.Buffer
	dCode := cli.Run(context.Background(), []string{"doctor", "--json"}, strings.NewReader(""), &dOut, &dErr, env)
	if dCode != 0 {
		t.Fatalf("doctor --json exit code = %d, want 0 (stderr=%q)", dCode, dErr.String())
	}
	var report port.DoctorReport
	if err := json.Unmarshal(dOut.Bytes(), &report); err != nil {
		t.Fatalf("unmarshal doctor JSON: %v (raw=%q)", err, dOut.String())
	}
	if !report.ConfigValid || !report.SmokeRenderOK {
		t.Errorf("expected ConfigValid & SmokeRenderOK true, got %+v", report)
	}
	foundBlocked := false
	for _, w := range report.SecurityWarnings {
		if strings.Contains(w.BlockedKey, "customSegments.pwn") {
			foundBlocked = true
		}
	}
	if !foundBlocked {
		t.Errorf("expected doctor SecurityWarnings to report customSegments.pwn, got %+v", report.SecurityWarnings)
	}

	// 3. Corrupted global config.jsonc must still render with exit 0 and append /agent-hud recovery notice on final line.
	cfgDir := filepath.Join(cfgHome, "agent-hud")
	if err := os.MkdirAll(cfgDir, 0o700); err != nil {
		t.Fatalf("mkdir cfgDir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(cfgDir, "config.jsonc"), []byte(`{ "preset": "full", INVALID`), 0o600); err != nil {
		t.Fatalf("write broken config.jsonc: %v", err)
	}

	var bOut, bErr bytes.Buffer
	bCode := cli.Run(context.Background(), []string{"render", "--host", "claude"}, strings.NewReader(`{"model":{"display_name":"Opus 4.6"}}`), &bOut, &bErr, env)
	if bCode != 0 {
		t.Fatalf("corrupted config render exit code = %d, want 0", bCode)
	}
	plainBroken := strings.TrimRight(stripANSI(bOut.String()), "\n")
	lines := strings.Split(plainBroken, "\n")
	if len(lines) < 2 {
		t.Fatalf("expected fallback status line + final notice line, got:\n%s", plainBroken)
	}
	lastLine := lines[len(lines)-1]
	if !strings.Contains(lastLine, "/agent-hud") {
		t.Errorf("expected final line to contain '/agent-hud' recovery guidance, got %q", lastLine)
	}
}

func TestDoctorCLIValidEmptyLayoutPassesSmoke(t *testing.T) {
	tmp := t.TempDir()
	cfgHome := filepath.Join(tmp, "xdg-cfg")
	cacheHome := filepath.Join(tmp, "xdg-cache")
	dataHome := filepath.Join(tmp, "xdg-data")
	wsDir := filepath.Join(tmp, "ws")
	cfgDir := filepath.Join(cfgHome, "agent-hud")
	for _, d := range []string{cfgDir, cacheHome, dataHome, wsDir} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatalf("mkdir %s: %v", d, err)
		}
	}
	if err := os.WriteFile(filepath.Join(cfgDir, "config.jsonc"), []byte(`{"layout":{"rows":[["duration"]]}}`+"\n"), 0o600); err != nil {
		t.Fatalf("write config.jsonc: %v", err)
	}

	env := map[string]string{
		"HOME":            tmp,
		"XDG_CONFIG_HOME": cfgHome,
		"XDG_CACHE_HOME":  cacheHome,
		"XDG_DATA_HOME":   dataHome,
		"PWD":             wsDir,
	}

	var stdout, stderr bytes.Buffer
	code := cli.Run(context.Background(), []string{"doctor", "--host", "all", "--json"}, strings.NewReader(""), &stdout, &stderr, env)
	if code != 0 {
		t.Fatalf("doctor --host all --json exit=%d, want 0 (stdout=%s stderr=%s)", code, stdout.String(), stderr.String())
	}
	var report port.DoctorReport
	if err := json.Unmarshal(stdout.Bytes(), &report); err != nil {
		t.Fatalf("unmarshal doctor JSON: %v (raw=%q)", err, stdout.String())
	}
	if !report.ConfigValid || !report.SmokeRenderOK || !report.OK {
		t.Fatalf("expected ConfigValid=true, SmokeRenderOK=true, OK=true for valid empty layout, got %+v", report)
	}
}
