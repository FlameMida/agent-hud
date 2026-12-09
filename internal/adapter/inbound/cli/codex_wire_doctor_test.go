package cli_test

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/FlameMida/agent-hud/internal/adapter/inbound/cli"
	"github.com/FlameMida/agent-hud/internal/app"
	"github.com/FlameMida/agent-hud/internal/port"
)

// hostIDs flattens a doctor report's host checks into their IDs.
func hostIDs(checks []port.HostCheck) []string {
	out := make([]string, len(checks))
	for i, c := range checks {
		out[i] = c.Host
	}
	return out
}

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
	if got, want := hostIDs(rep.Hosts), app.WireableHosts; !slices.Equal(got, want) {
		t.Fatalf("doctor --host all hosts = %v, want %v", got, want)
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
