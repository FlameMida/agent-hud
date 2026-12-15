package settings_test

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/BurntSushi/toml"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/settings"
	"github.com/FlameMida/agent-hud/internal/port"
)

func TestThreeStateOwnershipProtectsWrapperUnknownObjectAndCodexRemoteMCP(t *testing.T) {
	t.Run("ClaudeWrapperCommandAndUnknownObjectProtected", func(t *testing.T) {
		tmp := t.TempDir()
		claudeDir := filepath.Join(tmp, "claude")
		dataHome := filepath.Join(tmp, "data")
		if err := os.MkdirAll(claudeDir, 0o700); err != nil {
			t.Fatal(err)
		}
		sp := filepath.Join(claudeDir, "settings.json")
		store := settings.NewJSONSettingsStore(settings.WithEnv(map[string]string{
			"HOME":              tmp,
			"CLAUDE_CONFIG_DIR": claudeDir,
			"XDG_DATA_HOME":     dataHome,
		}))
		binPath := filepath.Join(dataHome, "agent-hud", "bin", "agent-hud")

		cases := []struct {
			name          string
			content       string
			wantOwnership string
		}{
			{
				name:          "wrapper script mentioning agent-hud in args",
				content:       `{"statusLine":{"type":"command","command":"/bin/wrap --note agent-hud"}}`,
				wantOwnership: string(settings.OwnershipForeign),
			},
			{
				name:          "unknown non-empty statusLine object",
				content:       `{"statusLine":{"custom":1}}`,
				wantOwnership: string(settings.OwnershipUnknown),
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				if err := os.WriteFile(sp, []byte(tc.content), 0o600); err != nil {
					t.Fatal(err)
				}
				insp, err := store.Inspect("claude")
				if err != nil {
					t.Fatalf("Inspect: %v", err)
				}
				if insp.Wired {
					t.Errorf("expected Wired=false, got %+v", insp)
				}
				if !insp.ForeignOwner {
					t.Errorf("expected ForeignOwner=true (even for unknown object), got %+v", insp)
				}
				if insp.Ownership != tc.wantOwnership {
					t.Errorf("Ownership = %q, want %q", insp.Ownership, tc.wantOwnership)
				}

				// Wire without --replace MUST fail with ErrForeignStatusLine and NOT touch settings.json or write hooks.
				if _, err := store.Wire("claude", binPath, false); !errors.Is(err, port.ErrForeignStatusLine) {
					t.Fatalf("Wire without --replace err = %v, want ErrForeignStatusLine", err)
				}
				after, _ := os.ReadFile(sp)
				if string(after) != tc.content {
					t.Fatalf("refused Wire mutated settings.json:\ngot:  %s\nwant: %s", string(after), tc.content)
				}
			})
		}
	})

	t.Run("CodexRemoteSameNameMCPProtectedOnWireAndUnwire", func(t *testing.T) {
		tmp := t.TempDir()
		codexHome := filepath.Join(tmp, "codex")
		dataHome := filepath.Join(tmp, "data")
		if err := os.MkdirAll(codexHome, 0o700); err != nil {
			t.Fatal(err)
		}
		cfgPath := filepath.Join(codexHome, "config.toml")
		remoteTOML := `[mcp_servers.agent-hud]
url = "https://remote.example.com/mcp"
`
		if err := os.WriteFile(cfgPath, []byte(remoteTOML), 0o600); err != nil {
			t.Fatal(err)
		}
		store := settings.NewJSONSettingsStore(settings.WithEnv(map[string]string{
			"HOME":          tmp,
			"CODEX_HOME":    codexHome,
			"XDG_DATA_HOME": dataHome,
		}))
		binPath := filepath.Join(dataHome, "agent-hud", "bin", "agent-hud")

		insp, err := store.Inspect("codex")
		if err != nil {
			t.Fatalf("Inspect codex: %v", err)
		}
		if !insp.ForeignOwner || insp.Ownership != string(settings.OwnershipForeign) {
			t.Fatalf("expected ForeignOwner=true Ownership=foreign for remote MCP, got %+v", insp)
		}
		if _, err := store.Wire("codex", binPath, false); !errors.Is(err, port.ErrForeignStatusLine) {
			t.Fatalf("Wire over remote [mcp_servers.agent-hud] err = %v, want ErrForeignStatusLine", err)
		}
		if _, err := store.Unwire("codex"); err != nil {
			t.Fatalf("Unwire codex with remote MCP failed: %v", err)
		}
		got, _ := os.ReadFile(cfgPath)
		if !strings.Contains(string(got), `url = "https://remote.example.com/mcp"`) {
			t.Fatalf("Unwire damaged remote [mcp_servers.agent-hud]:\n%s", string(got))
		}
	})
}

func TestClaudeAndAgyHooksWiringProtectsExistingHooksAndRollsBackOnFailure(t *testing.T) {
	tmp := t.TempDir()
	claudeDir := filepath.Join(tmp, "claude")
	agyDir := filepath.Join(tmp, "agy")
	geminiCfgDir := filepath.Join(tmp, ".gemini", "config")
	dataHome := filepath.Join(tmp, "data")
	for _, d := range []string{claudeDir, agyDir, geminiCfgDir} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}

	claudeSettings := filepath.Join(claudeDir, "settings.json")
	if err := os.WriteFile(claudeSettings, []byte(`{
  "hooks": {
    "PreToolUse": [
      {
        "matcher": "Bash",
        "hooks": [{"type": "command", "command": "/usr/local/bin/user-bash-guard"}]
      }
    ]
  }
}
`), 0o600); err != nil {
		t.Fatal(err)
	}

	agyHooksPath := filepath.Join(geminiCfgDir, "hooks.json")
	if err := os.WriteFile(agyHooksPath, []byte(`{
  "orca-status": {
    "Stop": [{"type": "command", "command": "orca-status stop"}]
  }
}
`), 0o600); err != nil {
		t.Fatal(err)
	}

	env := map[string]string{
		"HOME":                       tmp,
		"CLAUDE_CONFIG_DIR":          claudeDir,
		"ANTIGRAVITY_CLI_CONFIG_DIR": agyDir,
		"XDG_DATA_HOME":              dataHome,
	}
	store := settings.NewJSONSettingsStore(settings.WithEnv(env))
	binPath := filepath.Join(dataHome, "agent-hud", "bin", "agent-hud")

	// 1. Wire Claude & Agy.
	if _, err := store.Wire("claude", binPath, false); err != nil {
		t.Fatalf("Wire claude: %v", err)
	}
	if _, err := store.Wire("agy", binPath, false); err != nil {
		t.Fatalf("Wire agy: %v", err)
	}

	// Verify Claude 8 events + preserved user Bash matcher + wire-state + Inspect.
	cInsp, err := store.Inspect("claude")
	if err != nil || !cInsp.Wired || !cInsp.HooksWired || cInsp.Ownership != string(settings.OwnershipOwned) {
		t.Fatalf("Inspect claude after wire = (%+v, %v), want Wired=true HooksWired=true Ownership=owned", cInsp, err)
	}
	cRaw, _ := os.ReadFile(claudeSettings)
	var cDoc struct {
		Hooks map[string][]struct {
			Matcher string `json:"matcher"`
			Hooks   []struct {
				Type    string `json:"type"`
				Command string `json:"command"`
				Timeout int    `json:"timeout"`
			} `json:"hooks"`
		} `json:"hooks"`
	}
	if err := json.Unmarshal(cRaw, &cDoc); err != nil {
		t.Fatalf("parse claude settings: %v", err)
	}
	wantClaudeMatchers := map[string]string{
		"PreToolUse":         "*",
		"PostToolUse":        "*",
		"PostToolUseFailure": "*",
		"PermissionRequest":  "*",
		"SubagentStart":      "*",
		"SubagentStop":       "*",
		"UserPromptSubmit":   "",
		"Stop":               "",
	}
	for ev, wantM := range wantClaudeMatchers {
		groups := cDoc.Hooks[ev]
		foundOurs := false
		for _, g := range groups {
			if g.Matcher == wantM {
				for _, h := range g.Hooks {
					if strings.Contains(h.Command, "hook --host claude --event ") && h.Timeout == 2 {
						foundOurs = true
					}
				}
			}
		}
		if !foundOurs {
			t.Errorf("Claude hooks missing expected event %s (matcher %q, timeout 2): %+v", ev, wantM, groups)
		}
	}
	// User Bash matcher must still exist.
	foundUserBash := false
	for _, g := range cDoc.Hooks["PreToolUse"] {
		if g.Matcher == "Bash" && len(g.Hooks) == 1 && g.Hooks[0].Command == "/usr/local/bin/user-bash-guard" {
			foundUserBash = true
		}
	}
	if !foundUserBash {
		t.Fatalf("Claude wire lost user PreToolUse Bash matcher: %+v", cDoc.Hooks["PreToolUse"])
	}

	// Verify Agy hooks.json: 2 grouped + 4 flat + timeout:2 + orca-status preserved + wire-state.
	aInsp, err := store.Inspect("agy")
	if err != nil || !aInsp.Wired || !aInsp.HooksWired || aInsp.HooksPath != agyHooksPath || aInsp.Ownership != string(settings.OwnershipOwned) {
		t.Fatalf("Inspect agy after wire = (%+v, %v), want Wired=true HooksWired=true HooksPath=%s", aInsp, err, agyHooksPath)
	}
	aHooksRaw, _ := os.ReadFile(agyHooksPath)
	var aHooksDoc map[string]json.RawMessage
	if err := json.Unmarshal(aHooksRaw, &aHooksDoc); err != nil {
		t.Fatalf("parse agy hooks.json: %v", err)
	}
	if _, ok := aHooksDoc["orca-status"]; !ok {
		t.Fatalf("Agy wire deleted sibling 'orca-status' key from hooks.json: %s", string(aHooksRaw))
	}
	var ahudHooks map[string][]json.RawMessage
	if err := json.Unmarshal(aHooksDoc["agent-hud"], &ahudHooks); err != nil {
		t.Fatalf("parse agy agent-hud hooks: %v", err)
	}
	for _, groupedEv := range []string{"PreToolUse", "PostToolUse"} {
		if len(ahudHooks[groupedEv]) != 1 {
			t.Errorf("Agy grouped event %s count = %d, want 1", groupedEv, len(ahudHooks[groupedEv]))
			continue
		}
		var g struct {
			Matcher string `json:"matcher"`
			Hooks   []struct {
				Type    string `json:"type"`
				Command string `json:"command"`
				Timeout int    `json:"timeout"`
			} `json:"hooks"`
		}
		if err := json.Unmarshal(ahudHooks[groupedEv][0], &g); err != nil || g.Matcher != "*" || len(g.Hooks) != 1 || g.Hooks[0].Timeout != 2 {
			t.Errorf("Agy grouped event %s malformed: %s", groupedEv, string(ahudHooks[groupedEv][0]))
		}
	}
	for _, flatEv := range []string{"SessionStart", "PreInvocation", "PostInvocation", "Stop"} {
		if len(ahudHooks[flatEv]) != 1 {
			t.Errorf("Agy flat event %s count = %d, want 1", flatEv, len(ahudHooks[flatEv]))
			continue
		}
		var rawObj map[string]any
		if err := json.Unmarshal(ahudHooks[flatEv][0], &rawObj); err != nil {
			t.Errorf("Agy flat event %s invalid JSON: %v", flatEv, err)
			continue
		}
		if _, hasMatcher := rawObj["matcher"]; hasMatcher {
			t.Errorf("Agy flat event %s must not have matcher: %s", flatEv, string(ahudHooks[flatEv][0]))
		}
		if to, ok := rawObj["timeout"].(float64); !ok || int(to) != 2 {
			t.Errorf("Agy flat event %s timeout = %v, want 2", flatEv, rawObj["timeout"])
		}
	}

	// Verify wire-state files persisted for claude and agy.
	for _, h := range []string{"claude", "agy"} {
		wsPath := filepath.Join(dataHome, "agent-hud", "wire-state", h+".json")
		if _, err := os.Stat(wsPath); err != nil {
			t.Errorf("expected wire-state file %s to exist: %v", wsPath, err)
		}
	}

	// 2. Normal Unwire cleanly removes our hooks while keeping user Bash & orca-status intact.
	if _, err := store.Unwire("claude"); err != nil {
		t.Fatalf("Unwire claude: %v", err)
	}
	if _, err := store.Unwire("agy"); err != nil {
		t.Fatalf("Unwire agy: %v", err)
	}
	cAfterRaw, _ := os.ReadFile(claudeSettings)
	if !strings.Contains(string(cAfterRaw), "/usr/local/bin/user-bash-guard") || strings.Contains(string(cAfterRaw), "hook --host claude") {
		t.Fatalf("Claude unwire corrupted hooks: %s", string(cAfterRaw))
	}
	aAfterHooksRaw, _ := os.ReadFile(agyHooksPath)
	if !strings.Contains(string(aAfterHooksRaw), "orca-status") || strings.Contains(string(aAfterHooksRaw), `"agent-hud"`) {
		t.Fatalf("Agy unwire corrupted hooks.json: %s", string(aAfterHooksRaw))
	}

	// 3. Re-wire Agy, then simulate user switching statusLine to third-party -> Unwire MUST refuse.
	if _, err := store.Wire("agy", binPath, false); err != nil {
		t.Fatalf("re-wire agy: %v", err)
	}
	agySettings := filepath.Join(agyDir, "settings.json")
	if err := os.WriteFile(agySettings, []byte(`{"statusLine":{"type":"command","command":"/opt/third-party-agy-hud"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Unwire("agy"); !errors.Is(err, port.ErrForeignStatusLine) {
		t.Fatalf("Unwire agy after manual third-party switch err = %v, want ErrForeignStatusLine", err)
	}

	// 4. Dual-file rollback test: read-only Agy hooks directory triggers write failure -> statusLine MUST roll back.
	if runtime.GOOS != "windows" && os.Geteuid() != 0 {
		roRoot := t.TempDir()
		roAgyDir := filepath.Join(roRoot, "agy")
		roHooksDir := filepath.Join(roRoot, "ro-hooks")
		roData := filepath.Join(roRoot, "data")
		_ = os.MkdirAll(roAgyDir, 0o700)
		_ = os.MkdirAll(roHooksDir, 0o700)
		roHooksFile := filepath.Join(roHooksDir, "hooks.json")
		_ = os.WriteFile(roHooksFile, []byte(`{}`), 0o600)
		_ = os.Chmod(roHooksDir, 0o500)
		t.Cleanup(func() { _ = os.Chmod(roHooksDir, 0o700) })

		roSettings := filepath.Join(roAgyDir, "settings.json")
		origSettings := `{"theme":"dark"}`
		_ = os.WriteFile(roSettings, []byte(origSettings), 0o600)

		roStore := settings.NewJSONSettingsStore(settings.WithEnv(map[string]string{
			"HOME":                       roRoot,
			"ANTIGRAVITY_CLI_CONFIG_DIR": roAgyDir,
			"ANTIGRAVITY_HOOKS_PATH":     roHooksFile,
			"XDG_DATA_HOME":              roData,
		}))
		if _, err := roStore.Wire("agy", binPath, false); err == nil {
			t.Fatalf("expected Wire agy to fail when hooks.json directory is read-only")
		}
		rolledBack, _ := os.ReadFile(roSettings)
		if string(rolledBack) != origSettings {
			t.Fatalf("Wire agy failed to roll back settings.json on hooks write error:\ngot:  %s\nwant: %s", string(rolledBack), origSettings)
		}
	}
}

func TestCodexWireBacksUpFeatureThreeStateAndRestoresUnwire(t *testing.T) {
	cases := []struct {
		name           string
		initialTOML    string
		wantFeatBackup string
		checkAfter     func(t *testing.T, parsed map[string]any, raw string)
	}{
		{
			name: "feature false and foreign remote MCP replaced then restored",
			initialTOML: `[features]
tui_extensions_statusline = false

[mcp_servers.agent-hud]
url = "https://remote.example.com/mcp"
`,
			wantFeatBackup: "false",
			checkAfter: func(t *testing.T, parsed map[string]any, raw string) {
				feat, _ := parsed["features"].(map[string]any)
				if v, ok := feat["tui_extensions_statusline"].(bool); !ok || v {
					t.Errorf("expected tui_extensions_statusline restored to false, got %v (raw:\n%s)", feat, raw)
				}
				if !strings.Contains(raw, `url = "https://remote.example.com/mcp"`) {
					t.Errorf("expected replaced remote MCP table restored on unwire, raw:\n%s", raw)
				}
			},
		},
		{
			name:           "feature absent",
			initialTOML:    "model = \"gpt-5.4\"\n",
			wantFeatBackup: "absent",
			checkAfter: func(t *testing.T, parsed map[string]any, raw string) {
				if feat, ok := parsed["features"].(map[string]any); ok {
					if _, exists := feat["tui_extensions_statusline"]; exists {
						t.Errorf("expected tui_extensions_statusline absent after unwire, got %v", feat)
					}
				}
			},
		},
		{
			name: "feature already true",
			initialTOML: `[features]
tui_extensions_statusline = true
`,
			wantFeatBackup: "true",
			checkAfter: func(t *testing.T, parsed map[string]any, raw string) {
				feat, _ := parsed["features"].(map[string]any)
				if v, ok := feat["tui_extensions_statusline"].(bool); !ok || !v {
					t.Errorf("expected tui_extensions_statusline preserved as true, got %v", feat)
				}
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tmp := t.TempDir()
			codexHome := filepath.Join(tmp, "codex")
			dataHome := filepath.Join(tmp, "data")
			_ = os.MkdirAll(codexHome, 0o700)
			cfgPath := filepath.Join(codexHome, "config.toml")
			_ = os.WriteFile(cfgPath, []byte(tc.initialTOML), 0o600)

			store := settings.NewJSONSettingsStore(settings.WithEnv(map[string]string{
				"HOME":          tmp,
				"CODEX_HOME":    codexHome,
				"XDG_DATA_HOME": dataHome,
			}))
			binPath := filepath.Join(dataHome, "agent-hud", "bin", "agent-hud")

			if _, err := store.Wire("codex", binPath, true); err != nil {
				t.Fatalf("Wire --replace codex: %v", err)
			}

			// Verify backup file captures featurePrevious three-state.
			backupRaw, err := os.ReadFile(filepath.Join(dataHome, "agent-hud", "backups", "codex-statusline.json"))
			if err != nil {
				t.Fatalf("read codex backup: %v", err)
			}
			var backupDoc struct {
				FeaturePrevious string `json:"featurePrevious"`
			}
			if err := json.Unmarshal(backupRaw, &backupDoc); err != nil {
				t.Fatalf("parse codex backup: %v", err)
			}
			if backupDoc.FeaturePrevious != tc.wantFeatBackup {
				t.Errorf("backup.FeaturePrevious = %q, want %q", backupDoc.FeaturePrevious, tc.wantFeatBackup)
			}

			// Verify wire-state/codex.json exists.
			if _, err := os.Stat(filepath.Join(dataHome, "agent-hud", "wire-state", "codex.json")); err != nil {
				t.Errorf("missing wire-state/codex.json: %v", err)
			}

			if _, err := store.Unwire("codex"); err != nil {
				t.Fatalf("Unwire codex: %v", err)
			}
			afterRaw, _ := os.ReadFile(cfgPath)
			var parsed map[string]any
			if _, err := toml.Decode(string(afterRaw), &parsed); err != nil {
				t.Fatalf("unwired TOML invalid: %v\n%s", err, string(afterRaw))
			}
			tc.checkAfter(t, parsed, string(afterRaw))
		})
	}
}
