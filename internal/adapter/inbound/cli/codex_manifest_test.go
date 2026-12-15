package cli_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func repoRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatalf("could not locate repo root from %s", dir)
		}
		dir = parent
	}
}

func TestCodexPluginManifestsAndMultiHostCoexistence(t *testing.T) {
	root := repoRoot(t)

	// 1. Root MUST NOT have .mcp.json (prevents Claude Code / Agy from auto-spawning Codex MCP).
	if _, err := os.Stat(filepath.Join(root, ".mcp.json")); !os.IsNotExist(err) {
		t.Fatalf("repo root must NOT contain .mcp.json (use .mcp.codex.json to avoid Claude/Agy collision)")
	}

	// 2. .codex-plugin/plugin.json
	plugRaw, err := os.ReadFile(filepath.Join(root, ".codex-plugin", "plugin.json"))
	if err != nil {
		t.Fatalf("read .codex-plugin/plugin.json: %v", err)
	}
	var plug struct {
		Name       string `json:"name"`
		Version    string `json:"version"`
		Skills     string `json:"skills"`
		MCPServers string `json:"mcpServers"`
		Interface  struct {
			DisplayName string `json:"displayName"`
		} `json:"interface"`
	}
	if err := json.Unmarshal(plugRaw, &plug); err != nil {
		t.Fatalf("parse .codex-plugin/plugin.json: %v", err)
	}
	if plug.Name != "agent-hud" || plug.Skills != "./skills/" || plug.MCPServers != "./.mcp.codex.json" || plug.Interface.DisplayName == "" {
		t.Fatalf("unexpected .codex-plugin/plugin.json: %+v", plug)
	}
	for _, rel := range []string{plug.Skills, plug.MCPServers} {
		if _, err := os.Stat(filepath.Join(root, rel)); err != nil {
			t.Fatalf("referenced path %q does not exist: %v", rel, err)
		}
	}

	// 3. .mcp.codex.json
	mcpRaw, err := os.ReadFile(filepath.Join(root, ".mcp.codex.json"))
	if err != nil {
		t.Fatalf("read .mcp.codex.json: %v", err)
	}
	var mcpDoc struct {
		MCPServers map[string]struct {
			Command string   `json:"command"`
			Args    []string `json:"args"`
		} `json:"mcpServers"`
	}
	if err := json.Unmarshal(mcpRaw, &mcpDoc); err != nil {
		t.Fatalf("parse .mcp.codex.json: %v", err)
	}
	srv, ok := mcpDoc.MCPServers["agent-hud"]
	if !ok || srv.Command != "agent-hud" || !slices.Equal(srv.Args, []string{"mcp"}) {
		t.Fatalf("unexpected .mcp.codex.json agent-hud entry: %+v", mcpDoc)
	}

	// 4. .agents/plugins/marketplace.json
	mktRaw, err := os.ReadFile(filepath.Join(root, ".agents", "plugins", "marketplace.json"))
	if err != nil {
		t.Fatalf("read .agents/plugins/marketplace.json: %v", err)
	}
	var mkt struct {
		Name    string `json:"name"`
		Plugins []struct {
			Name   string `json:"name"`
			Source struct {
				Source string `json:"source"`
				Path   string `json:"path"`
			} `json:"source"`
		} `json:"plugins"`
	}
	if err := json.Unmarshal(mktRaw, &mkt); err != nil {
		t.Fatalf("parse marketplace.json: %v", err)
	}
	if mkt.Name != "agent-hud" || len(mkt.Plugins) != 1 || mkt.Plugins[0].Name != "agent-hud" || mkt.Plugins[0].Source.Path != "./" {
		t.Fatalf("unexpected marketplace.json: %+v", mkt)
	}

	// 5. package.json files list includes Codex manifests and still has zero runtime dependencies.
	pkgRaw, err := os.ReadFile(filepath.Join(root, "package.json"))
	if err != nil {
		t.Fatalf("read package.json: %v", err)
	}
	var pkg struct {
		Files        []string          `json:"files"`
		Dependencies map[string]string `json:"dependencies"`
	}
	if err := json.Unmarshal(pkgRaw, &pkg); err != nil {
		t.Fatalf("parse package.json: %v", err)
	}
	if len(pkg.Dependencies) != 0 {
		t.Fatalf("package.json must keep zero runtime dependencies, got %+v", pkg.Dependencies)
	}
	for _, wantFile := range []string{".codex-plugin", ".mcp.codex.json", ".agents"} {
		if !slices.Contains(pkg.Files, wantFile) {
			t.Fatalf("package.json files missing %q: %v", wantFile, pkg.Files)
		}
	}

	// 6. skills/agent-hud/SKILL.md mentions Codex wiring and /statusline picker.
	skillRaw, err := os.ReadFile(filepath.Join(root, "skills", "agent-hud", "SKILL.md"))
	if err != nil {
		t.Fatalf("read skills/agent-hud/SKILL.md: %v", err)
	}
	skillText := string(skillRaw)
	for _, kw := range []string{"--host codex", "/statusline", "agent-hud mcp"} {
		if !strings.Contains(skillText, kw) {
			t.Fatalf("skills/agent-hud/SKILL.md missing %q", kw)
		}
	}
}

func TestUnifiedSkillAndPluginManifestsV2LifecycleParity(t *testing.T) {
	root := repoRoot(t)

	skillRaw, err := os.ReadFile(filepath.Join(root, "skills", "agent-hud", "SKILL.md"))
	if err != nil {
		t.Fatalf("read skills/agent-hud/SKILL.md: %v", err)
	}
	skill := string(skillRaw)
	requiredSkillTokens := []string{
		"init --detect --json",
		"init --apply",
		"config inspect --json",
		"config apply",
		"config themes --json",
		"config preview",
		"config undo --json",
		"config reset --json",
		"doctor --fix --json",
		"sync --json",
		"uninstall --plan --json",
		"uninstall --apply",
		"--resume",
		"--expected-run-id",
		"hasUnfinishedJournal",
		"resume_run_id_mismatch",
		"resume_target_drift",
		"daemon_flush_unverified",
		"--confirm-purge",
		"--replace-hosts",
		"Preset & Theme",
		"Layout & Spacing",
		"Language & Metrics",
		"Pricing & Sync",
		"Scope & Overrides",
		"--host codex",
		"/statusline",
		"agent-hud mcp",
	}
	for _, tok := range requiredSkillTokens {
		if !strings.Contains(skill, tok) {
			t.Errorf("skills/agent-hud/SKILL.md missing required v2 token %q", tok)
		}
	}
	for _, forbidden := range []string{"pi install npm:agent-hud", "scripts/ensure-binary.sh"} {
		if strings.Contains(skill, forbidden) {
			t.Errorf("skills/agent-hud/SKILL.md contains forbidden legacy text %q", forbidden)
		}
	}

	// .antigravity-plugin/plugin.json
	agyRaw, err := os.ReadFile(filepath.Join(root, ".antigravity-plugin", "plugin.json"))
	if err != nil {
		t.Fatalf("read .antigravity-plugin/plugin.json: %v", err)
	}
	var agyPlug struct {
		SuggestedPrompts []string `json:"suggestedPrompts"`
	}
	if err := json.Unmarshal(agyRaw, &agyPlug); err != nil {
		t.Fatalf("parse .antigravity-plugin/plugin.json: %v", err)
	}
	for _, want := range []string{"/agent-hud init", "/agent-hud config", "/agent-hud doctor"} {
		if !slices.Contains(agyPlug.SuggestedPrompts, want) {
			t.Errorf(".antigravity-plugin/plugin.json suggestedPrompts missing %q: %v", want, agyPlug.SuggestedPrompts)
		}
	}
	if slices.Contains(agyPlug.SuggestedPrompts, "/agent-hud setup") {
		t.Errorf(".antigravity-plugin/plugin.json suggestedPrompts still contains legacy '/agent-hud setup'")
	}

	// .codex-plugin/plugin.json
	codexRaw, err := os.ReadFile(filepath.Join(root, ".codex-plugin", "plugin.json"))
	if err != nil {
		t.Fatalf("read .codex-plugin/plugin.json: %v", err)
	}
	var codexPlug struct {
		Skills     string `json:"skills"`
		MCPServers string `json:"mcpServers"`
		Interface  struct {
			DefaultPrompt []string `json:"defaultPrompt"`
		} `json:"interface"`
	}
	if err := json.Unmarshal(codexRaw, &codexPlug); err != nil {
		t.Fatalf("parse .codex-plugin/plugin.json: %v", err)
	}
	if codexPlug.Skills != "./skills/" || codexPlug.MCPServers != "./.mcp.codex.json" {
		t.Errorf(".codex-plugin/plugin.json skills/mcpServers altered: %+v", codexPlug)
	}
	for _, want := range []string{"/agent-hud init", "/agent-hud config", "/agent-hud doctor"} {
		if !slices.Contains(codexPlug.Interface.DefaultPrompt, want) {
			t.Errorf(".codex-plugin/plugin.json interface.defaultPrompt missing %q: %v", want, codexPlug.Interface.DefaultPrompt)
		}
	}
	if slices.Contains(codexPlug.Interface.DefaultPrompt, "/agent-hud setup") {
		t.Errorf(".codex-plugin/plugin.json interface.defaultPrompt still contains legacy '/agent-hud setup'")
	}

	// .claude-plugin/plugin.json and marketplace.json
	assertFourHosts := func(label, desc string) {
		t.Helper()
		for _, host := range []string{"Claude Code", "Antigravity", "Pi", "Codex"} {
			if !strings.Contains(desc, host) {
				t.Errorf("%s description missing %q: %q", label, host, desc)
			}
		}
	}
	cpRaw, err := os.ReadFile(filepath.Join(root, ".claude-plugin", "plugin.json"))
	if err != nil {
		t.Fatalf("read .claude-plugin/plugin.json: %v", err)
	}
	var cp struct {
		Description string `json:"description"`
	}
	if err := json.Unmarshal(cpRaw, &cp); err != nil {
		t.Fatalf("parse .claude-plugin/plugin.json: %v", err)
	}
	assertFourHosts(".claude-plugin/plugin.json", cp.Description)

	cmRaw, err := os.ReadFile(filepath.Join(root, ".claude-plugin", "marketplace.json"))
	if err != nil {
		t.Fatalf("read .claude-plugin/marketplace.json: %v", err)
	}
	var cm struct {
		Metadata struct {
			Description string `json:"description"`
		} `json:"metadata"`
		Plugins []struct {
			Description string `json:"description"`
		} `json:"plugins"`
	}
	if err := json.Unmarshal(cmRaw, &cm); err != nil {
		t.Fatalf("parse .claude-plugin/marketplace.json: %v", err)
	}
	if len(cm.Plugins) == 0 {
		t.Fatalf(".claude-plugin/marketplace.json plugins is empty")
	}
	assertFourHosts(".claude-plugin/marketplace.json metadata", cm.Metadata.Description)
	assertFourHosts(".claude-plugin/marketplace.json plugins[0]", cm.Plugins[0].Description)
}
