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
	"github.com/FlameMida/agent-hud/internal/port"
)

func TestCLIDoctorAllHostsAndCodexFeatureFlagDiagnostics(t *testing.T) {
	tmp := t.TempDir()
	codexHome := filepath.Join(tmp, "codex-home")
	if err := os.MkdirAll(codexHome, 0o700); err != nil {
		t.Fatal(err)
	}

	env := map[string]string{
		"HOME":                tmp,
		"XDG_CONFIG_HOME":     filepath.Join(tmp, "cfg"),
		"XDG_CACHE_HOME":      filepath.Join(tmp, "cache"),
		"XDG_DATA_HOME":       filepath.Join(tmp, "data"),
		"PI_CODING_AGENT_DIR": filepath.Join(tmp, "pi"),
		"CODEX_HOME":          codexHome,
		"PWD":                 tmp,
	}

	// 1. Wire codex via CLI.
	var out, errBuf bytes.Buffer
	code := cli.Run(context.Background(), []string{"wire", "--host", "codex"}, nil, &out, &errBuf, env)
	if code != 0 {
		t.Fatalf("wire --host codex exit = %d, want 0; stderr=%s", code, errBuf.String())
	}

	// 2. doctor --host all --json must include claude, agy, pi, codex (4 hosts) and smokeRenderOk=true.
	out.Reset()
	errBuf.Reset()
	code = cli.Run(context.Background(), []string{"doctor", "--host", "all", "--json"}, nil, &out, &errBuf, env)
	if code != 0 {
		t.Fatalf("doctor --host all exit = %d, want 0; stderr=%s", code, errBuf.String())
	}
	var rep port.DoctorReport
	if err := json.Unmarshal(out.Bytes(), &rep); err != nil {
		t.Fatalf("unmarshal doctor report: %v\n%s", err, out.String())
	}
	if len(rep.Hosts) != 4 || rep.Hosts[0].Host != "claude" || rep.Hosts[1].Host != "agy" || rep.Hosts[2].Host != "pi" || rep.Hosts[3].Host != "codex" {
		t.Fatalf("doctor --host all hosts = %+v, want [claude agy pi codex]", rep.Hosts)
	}
	if !rep.SmokeRenderOK || !rep.OK {
		t.Fatalf("doctor expected SmokeRenderOK=true OK=true, got %+v", rep)
	}
	if !rep.Hosts[3].Wired {
		t.Fatalf("codex host expected Wired=true, got %+v", rep.Hosts[3])
	}

	// 3. Disable features.tui_extensions_statusline -> doctor --host codex reports Wired=false + clear StatusMessage.
	cfgPath := filepath.Join(codexHome, "config.toml")
	raw, _ := os.ReadFile(cfgPath)
	disabledFlag := strings.Replace(string(raw), "tui_extensions_statusline = true", "tui_extensions_statusline = false", 1)
	if err := os.WriteFile(cfgPath, []byte(disabledFlag), 0o600); err != nil {
		t.Fatal(err)
	}

	out.Reset()
	errBuf.Reset()
	code = cli.Run(context.Background(), []string{"doctor", "--host", "codex", "--json"}, nil, &out, &errBuf, env)
	if code != 0 {
		t.Fatalf("doctor --host codex exit = %d, want 0", code)
	}
	var repFlag port.DoctorReport
	if err := json.Unmarshal(out.Bytes(), &repFlag); err != nil {
		t.Fatalf("unmarshal doctor codex: %v", err)
	}
	if len(repFlag.Hosts) != 1 || repFlag.Hosts[0].Wired {
		t.Fatalf("codex with feature flag off should be Wired=false: %+v", repFlag.Hosts)
	}
	if !strings.Contains(repFlag.Hosts[0].StatusMessage, "tui_extensions_statusline") {
		t.Fatalf("expected statusMessage mentioning tui_extensions_statusline, got %q", repFlag.Hosts[0].StatusMessage)
	}

	// 3b. Enable feature flag again, set mcp_servers.agent-hud enabled = false -> doctor reports disabled MCP server.
	disabledMCP := strings.Replace(string(raw), `args = ["mcp"]`, "args = [\"mcp\"]\nenabled = false", 1)
	if err := os.WriteFile(cfgPath, []byte(disabledMCP), 0o600); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	errBuf.Reset()
	code = cli.Run(context.Background(), []string{"doctor", "--host", "codex", "--json"}, nil, &out, &errBuf, env)
	if code != 0 {
		t.Fatalf("doctor --host codex (disabled mcp) exit = %d, want 0", code)
	}
	var repMCP port.DoctorReport
	if err := json.Unmarshal(out.Bytes(), &repMCP); err != nil {
		t.Fatalf("unmarshal doctor codex disabled mcp: %v", err)
	}
	if len(repMCP.Hosts) != 1 || repMCP.Hosts[0].Wired || !strings.Contains(repMCP.Hosts[0].StatusMessage, "disabled") {
		t.Fatalf("expected disabled MCP status message, got %+v", repMCP.Hosts)
	}
	// Restore original wired config before unwire check.
	if err := os.WriteFile(cfgPath, raw, 0o600); err != nil {
		t.Fatal(err)
	}

	// 4. Unwire via CLI.
	out.Reset()
	errBuf.Reset()
	code = cli.Run(context.Background(), []string{"unwire", "--host", "codex"}, nil, &out, &errBuf, env)
	if code != 0 {
		t.Fatalf("unwire --host codex exit = %d, want 0; stderr=%s", code, errBuf.String())
	}

	// 5. Foreign provider conflict via CLI returns exit code 3.
	foreignCfg := "[tui]\nstatus_line_provider = { server = \"other\", tool = \"statusline\" }\n"
	if err := os.WriteFile(cfgPath, []byte(foreignCfg), 0o600); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	errBuf.Reset()
	code = cli.Run(context.Background(), []string{"wire", "--host", "codex"}, nil, &out, &errBuf, env)
	if code != 3 {
		t.Fatalf("wire --host codex conflict exit = %d, want 3; stderr=%s", code, errBuf.String())
	}
}

// TestCLIUnwireCodexWarnsWhenBackupIsKept pins the CLI half of the contract:
// when the previous provider cannot be put back, unwire still succeeds (exit 0)
// but must tell the user on stderr that the backup was kept and where. Without
// that line the user only sees "unwired codex" and never learns the backup exists.
func TestCLIUnwireCodexWarnsWhenBackupIsKept(t *testing.T) {
	tmp := t.TempDir()
	codexHome := filepath.Join(tmp, "codex-home")
	dataDir := filepath.Join(tmp, "data")
	if err := os.MkdirAll(codexHome, 0o700); err != nil {
		t.Fatal(err)
	}
	env := map[string]string{
		"HOME":            tmp,
		"XDG_CONFIG_HOME": filepath.Join(tmp, "cfg"),
		"XDG_CACHE_HOME":  filepath.Join(tmp, "cache"),
		"XDG_DATA_HOME":   dataDir,
		"CODEX_HOME":      codexHome,
		"PWD":             tmp,
	}
	cfgPath := filepath.Join(codexHome, "config.toml")
	if err := os.WriteFile(cfgPath, []byte("[tui]\nstatus_line_provider = { server = \"other-hud\", tool = \"statusline\" }\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	var out, errBuf bytes.Buffer
	if code := cli.Run(context.Background(), []string{"wire", "--host", "codex", "--replace"}, nil, &out, &errBuf, env); code != 0 {
		t.Fatalf("wire --replace exit = %d, want 0; stderr=%s", code, errBuf.String())
	}
	backupPath := filepath.Join(dataDir, "agent-hud", "backups", "codex-statusline.json")
	if _, err := os.Stat(backupPath); err != nil {
		t.Fatalf("wire --replace must leave a backup: %v", err)
	}

	// The user redefines `tui` as a scalar: the backed-up provider can no longer be
	// placed, but agent-hud's own keys must still go.
	raw, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	rewritten := "tui = \"x\"\n" + string(raw[strings.Index(string(raw), "[mcp_servers.agent-hud]"):])
	if err := os.WriteFile(cfgPath, []byte(rewritten), 0o600); err != nil {
		t.Fatal(err)
	}

	out.Reset()
	errBuf.Reset()
	if code := cli.Run(context.Background(), []string{"unwire", "--host", "codex"}, nil, &out, &errBuf, env); code != 0 {
		t.Fatalf("unwire --host codex exit = %d, want 0; stderr=%s", code, errBuf.String())
	}
	if !strings.HasPrefix(out.String(), "unwired codex") {
		t.Fatalf("stdout must report the unwire, got %q", out.String())
	}
	if warn := errBuf.String(); !strings.HasPrefix(warn, "warning: ") || !strings.Contains(warn, backupPath) {
		t.Fatalf("stderr must warn that the backup was kept and name it, got %q", warn)
	}
	if _, err := os.Stat(backupPath); err != nil {
		t.Fatalf("the backup must still exist after a skipped restore: %v", err)
	}
}
