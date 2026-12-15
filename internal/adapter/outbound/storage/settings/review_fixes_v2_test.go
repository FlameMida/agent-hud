package settings_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	agenthud "github.com/FlameMida/agent-hud"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/settings"
	"github.com/FlameMida/agent-hud/internal/port"
)

func TestReviewCodexAndPiWireRollbackOnWireStateFailure(t *testing.T) {
	tmp := t.TempDir()
	dataHome := filepath.Join(tmp, "data")
	codexHome := filepath.Join(tmp, "codex")
	piDir := filepath.Join(tmp, "pi")
	if err := os.MkdirAll(codexHome, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(piDir, 0o700); err != nil {
		t.Fatal(err)
	}
	// Block <DataDir>/wire-state creation by placing a regular file at that exact path.
	ahudData := filepath.Join(dataHome, "agent-hud")
	if err := os.MkdirAll(ahudData, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ahudData, "wire-state"), []byte("blocker"), 0o600); err != nil {
		t.Fatal(err)
	}

	codexOrig := "[tui]\n# original codex config\n"
	codexPath := filepath.Join(codexHome, "config.toml")
	if err := os.WriteFile(codexPath, []byte(codexOrig), 0o600); err != nil {
		t.Fatal(err)
	}
	piOrig := `{"packages":["npm:other-pkg"]}` + "\n"
	piPath := filepath.Join(piDir, "settings.json")
	if err := os.WriteFile(piPath, []byte(piOrig), 0o600); err != nil {
		t.Fatal(err)
	}

	env := map[string]string{
		"HOME":                tmp,
		"XDG_DATA_HOME":       dataHome,
		"CODEX_HOME":          codexHome,
		"PI_CODING_AGENT_DIR": piDir,
	}
	store := settings.NewJSONSettingsStore(
		settings.WithEnv(env),
		settings.WithEmbeddedPiPackage(agenthud.PiPackageFS, "2.0.0-test"),
	)
	binPath := filepath.Join(ahudData, "bin", "agent-hud")

	if _, err := store.Wire("codex", binPath, false); err == nil {
		t.Fatalf("expected Codex Wire to fail when wire-state cannot be written")
	}
	if got, _ := os.ReadFile(codexPath); string(got) != codexOrig {
		t.Fatalf("Codex config.toml was NOT rolled back after wire-state failure:\n%s", string(got))
	}

	if _, err := store.Wire("pi", binPath, false); err == nil {
		t.Fatalf("expected Pi Wire to fail when wire-state cannot be written")
	}
	if got, _ := os.ReadFile(piPath); string(got) != piOrig {
		t.Fatalf("Pi settings.json was NOT rolled back after wire-state failure:\n%s", string(got))
	}
}

func TestReviewClaudeMixedMatcherGroupUnwire(t *testing.T) {
	tmp := t.TempDir()
	claudeDir := filepath.Join(tmp, ".claude")
	if err := os.MkdirAll(claudeDir, 0o700); err != nil {
		t.Fatal(err)
	}
	sp := filepath.Join(claudeDir, "settings.json")
	mixed := `{
  "statusLine": { "type": "command", "command": "/usr/local/bin/agent-hud render --host claude" },
  "hooks": {
    "PreToolUse": [
      {
        "matcher": "*",
        "hooks": [
          { "type": "command", "command": "/usr/local/bin/user-hook" },
          { "type": "command", "command": "/usr/local/bin/agent-hud hook --host claude --event pre-tool", "timeout": 2 }
        ]
      }
    ]
  }
}`
	if err := os.WriteFile(sp, []byte(mixed), 0o600); err != nil {
		t.Fatal(err)
	}
	store := settings.NewJSONSettingsStore(settings.WithEnv(map[string]string{
		"HOME":          tmp,
		"XDG_DATA_HOME": filepath.Join(tmp, "data"),
	}))
	if _, err := store.Unwire("claude"); err != nil {
		t.Fatalf("Unwire claude failed: %v", err)
	}
	afterRaw, err := os.ReadFile(sp)
	if err != nil {
		t.Fatal(err)
	}
	after := string(afterRaw)
	if strings.Contains(after, "agent-hud hook") {
		t.Fatalf("mixed matcher group still contains agent-hud hook after Unwire:\n%s", after)
	}
	if !strings.Contains(after, "/usr/local/bin/user-hook") {
		t.Fatalf("user hook in mixed matcher group was lost:\n%s", after)
	}
}

func TestReviewAgyInspectHooksConflictAndCorruptHooksJSON(t *testing.T) {
	tmp := t.TempDir()
	agySettingsPath := filepath.Join(tmp, ".gemini", "antigravity-cli", "settings.json")
	agyHooksPath := filepath.Join(tmp, ".gemini", "config", "hooks.json")
	if err := os.MkdirAll(filepath.Dir(agySettingsPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(agyHooksPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(agySettingsPath, []byte(`{"statusLine":{"type":"command","command":"/usr/local/bin/agent-hud render --host agy"}}`), 0o600); err != nil {
		t.Fatal(err)
	}

	env := map[string]string{
		"HOME":                   tmp,
		"XDG_DATA_HOME":          filepath.Join(tmp, "data"),
		"ANTIGRAVITY_HOOKS_PATH": agyHooksPath,
	}
	store := settings.NewJSONSettingsStore(settings.WithEnv(env))

	// 1. Foreign "agent-hud" entry in hooks.json -> MUST NOT report contradictory Ownership=="owned" or Wired==true.
	if err := os.WriteFile(agyHooksPath, []byte(`{"agent-hud":{"Stop":[{"type":"command","command":"/opt/foreign/stop"}]}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	st, err := store.Inspect("agy")
	if err != nil {
		t.Fatalf("Inspect agy failed: %v", err)
	}
	if !st.ForeignOwner || st.Ownership != "foreign" || st.Wired {
		t.Fatalf("contradictory Inspect(agy) with foreign hooks.json: %+v", st)
	}

	// 2. Corrupt hooks.json -> MUST report ForeignOwner=true, Ownership="unknown", Wired=false.
	if err := os.WriteFile(agyHooksPath, []byte(`{ CORRUPT`), 0o600); err != nil {
		t.Fatal(err)
	}
	stCorrupt, err := store.Inspect("agy")
	if err != nil {
		t.Fatalf("Inspect agy corrupt hooks failed: %v", err)
	}
	if !stCorrupt.ForeignOwner || stCorrupt.Ownership != "unknown" || stCorrupt.Wired {
		t.Fatalf("expected unknown/foreign blocking state for corrupt agy hooks.json, got %+v", stCorrupt)
	}
}

func TestReviewCodexNonTableNonStringArgsAndInlineMCPBackupRestore(t *testing.T) {
	tmp := t.TempDir()
	codexHome := filepath.Join(tmp, "codex")
	dataHome := filepath.Join(tmp, "data")
	if err := os.MkdirAll(codexHome, 0o700); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(codexHome, "config.toml")
	env := map[string]string{
		"HOME":          tmp,
		"XDG_DATA_HOME": dataHome,
		"CODEX_HOME":    codexHome,
	}
	store := settings.NewJSONSettingsStore(settings.WithEnv(env))
	binPath := filepath.Join(dataHome, "agent-hud", "bin", "agent-hud")

	// 1. Non-table scalar mcp_servers.agent-hud -> OwnershipUnknown & ForeignOwner=true.
	if err := os.WriteFile(cfgPath, []byte("[mcp_servers]\nagent-hud = \"scalar\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	stScalar, err := store.Inspect("codex")
	if err != nil {
		t.Fatalf("Inspect scalar: %v", err)
	}
	if !stScalar.ForeignOwner || stScalar.Ownership != "unknown" {
		t.Fatalf("scalar mcp_servers.agent-hud expected ForeignOwner=true Ownership=unknown, got %+v", stScalar)
	}

	// 2. Non-string element in args -> ForeignOwner=true (never misclassified as owned).
	if err := os.WriteFile(cfgPath, []byte("[mcp_servers.agent-hud]\ncommand = \"/usr/local/bin/agent-hud\"\nargs = [\"mcp\", 123]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	stArgs, err := store.Inspect("codex")
	if err != nil {
		t.Fatalf("Inspect non-string args: %v", err)
	}
	if !stArgs.ForeignOwner || stArgs.Ownership == "owned" {
		t.Fatalf("non-string args should be foreign, got %+v", stArgs)
	}

	// 3. Inline table under [mcp_servers] followed by [other_section] -> replace + unwire restores under [mcp_servers]!
	inlineCfg := "[mcp_servers]\nagent-hud = { url = \"https://remote.example/mcp\" }\n\n[other_section]\nkeep = true\n"
	if err := os.WriteFile(cfgPath, []byte(inlineCfg), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Wire("codex", binPath, true); err != nil {
		t.Fatalf("Wire --replace codex failed: %v", err)
	}
	if _, err := store.Unwire("codex"); err != nil {
		t.Fatalf("Unwire codex failed: %v", err)
	}
	restored, _ := os.ReadFile(cfgPath)
	stRestored, err := store.Inspect("codex")
	if err != nil {
		t.Fatalf("Inspect restored codex: %v\n%s", err, string(restored))
	}
	if !stRestored.ForeignOwner {
		t.Fatalf("restored inline remote MCP under [mcp_servers] was lost or placed under wrong section:\n%s", string(restored))
	}
}

func TestReviewPiManagedDirOwnershipThirdPartyBasenameAndLocalSourcePreservation(t *testing.T) {
	tmp := t.TempDir()
	dataHome := filepath.Join(tmp, "data")
	piDir := filepath.Join(tmp, "pi")
	if err := os.MkdirAll(piDir, 0o700); err != nil {
		t.Fatal(err)
	}
	env := map[string]string{
		"HOME":                tmp,
		"XDG_DATA_HOME":       dataHome,
		"PI_CODING_AGENT_DIR": piDir,
	}
	store := settings.NewJSONSettingsStore(
		settings.WithEnv(env),
		settings.WithEmbeddedPiPackage(agenthud.PiPackageFS, "2.0.0-test"),
	)
	sp := filepath.Join(piDir, "settings.json")
	managedDir := filepath.Join(dataHome, "agent-hud", "pi-package")

	// 1. Managed <DataDir>/pi-package without package.json and without pi-wire.json -> MUST still be Ownership=="owned", Wired==false.
	if err := os.WriteFile(sp, []byte(`{"packages":["`+filepath.ToSlash(managedDir)+`"]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	stManaged, err := store.Inspect("pi")
	if err != nil {
		t.Fatalf("Inspect managed pi: %v", err)
	}
	if stManaged.Ownership != "owned" || stManaged.Wired {
		t.Fatalf("missing managed pi-package expected Ownership=owned Wired=false, got %+v", stManaged)
	}

	// 2. Unrelated directory named "agent-hud" WITHOUT valid agent-hud package.json -> MUST NOT be claimed as owned.
	thirdPartyDir := filepath.Join(tmp, "unrelated", "agent-hud")
	if err := os.MkdirAll(thirdPartyDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(thirdPartyDir, "package.json"), []byte(`{"name":"someone-elses-pkg"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sp, []byte(`{"packages":["`+filepath.ToSlash(thirdPartyDir)+`"]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	stThird, err := store.Inspect("pi")
	if err != nil {
		t.Fatalf("Inspect third party dir: %v", err)
	}
	if stThird.Ownership != "none" || stThird.Wired {
		t.Fatalf("third-party dir named agent-hud misclassified as owned: %+v", stThird)
	}

	// 3. Valid local agent-hud repo dir coexisting with legacy npm:agent-hud -> wire strips npm:agent-hud and preserves local repo dir!
	validLocal := filepath.Join(tmp, "my-valid-repo")
	if err := os.MkdirAll(filepath.Join(validLocal, "adapters", "pi"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(validLocal, "package.json"), []byte(`{"name":"agent-hud","pi":{"extensions":["./adapters/pi/index.ts"]}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sp, []byte(`{"packages":["`+filepath.ToSlash(validLocal)+`","npm:agent-hud"]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	res, err := store.WireWithOptions("pi", filepath.Join(dataHome, "agent-hud", "bin", "agent-hud"), port.WireOptions{})
	if err != nil {
		t.Fatalf("Wire pi failed: %v", err)
	}
	if filepath.Clean(res.Command) != filepath.Clean(validLocal) {
		t.Fatalf("wirePi overwrote existing valid local source %q with %q", validLocal, res.Command)
	}
	rawAfter, _ := os.ReadFile(sp)
	var doc struct {
		Packages []string `json:"packages"`
	}
	if err := json.Unmarshal(rawAfter, &doc); err != nil || len(doc.Packages) != 1 || filepath.Clean(doc.Packages[0]) != filepath.Clean(validLocal) {
		t.Fatalf("expected single preserved valid local source after stripping legacy npm, got: %s", string(rawAfter))
	}
}
