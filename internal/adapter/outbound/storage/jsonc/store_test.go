package jsonc_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tailscale/hujson"

	"github.com/FlameMida/agent-hud/internal/adapter/inbound/cli"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/jsonc"
	"github.com/FlameMida/agent-hud/internal/domain/config"
	"github.com/FlameMida/agent-hud/internal/port"
)

func TestConfigSetPreservesCommentsAndSupportsUndo(t *testing.T) {
	cfgHome := t.TempDir()
	cfgDir := filepath.Join(cfgHome, "agent-hud")
	if err := os.MkdirAll(cfgDir, 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	cfgPath := filepath.Join(cfgDir, "config.jsonc")

	initial := `// 中文注释：头部配置说明
{
  "preset": "full",

  "theme": {
    "colors": {
      "model": "bright_blue" // 中文注释：行内模型颜色
    }
  },

  "metrics": {
    "default": {
      "valueFormat": "both"
    }
  }
}
// 中文注释：尾部保留说明
`
	if err := os.WriteFile(cfgPath, []byte(initial), 0o600); err != nil {
		t.Fatalf("write initial config.jsonc: %v", err)
	}

	env := map[string]string{
		"XDG_CONFIG_HOME": cfgHome,
		"PWD":             t.TempDir(),
	}

	// 1. Update two keys via CLI and assert all 3 Chinese comments + blank lines are preserved verbatim.
	var stdout, stderr bytes.Buffer
	code := cli.Run(
		context.Background(),
		[]string{"config", "set", "theme.colors.model=#7aa2f7", "metrics.default.valueFormat=fraction"},
		strings.NewReader(""),
		&stdout,
		&stderr,
		env,
	)
	if code != 0 {
		t.Fatalf("config set failed with code %d (stderr=%q)", code, stderr.String())
	}

	updatedBytes, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatalf("read updated config.jsonc: %v", err)
	}
	updated := string(updatedBytes)
	for _, comment := range []string{
		"// 中文注释：头部配置说明",
		"// 中文注释：行内模型颜色",
		"// 中文注释：尾部保留说明",
	} {
		if !strings.Contains(updated, comment) {
			t.Errorf("expected comment %q to be preserved after config set; got:\n%s", comment, updated)
		}
	}

	store := jsonc.NewStore(cfgDir)
	prof, _, err := store.LoadEffective(env["PWD"], "")
	if err != nil {
		t.Fatalf("LoadEffective after set: %v", err)
	}
	if prof.Theme.Colors.Model != "#7aa2f7" {
		t.Errorf("theme.colors.model = %q, want #7aa2f7", prof.Theme.Colors.Model)
	}
	if prof.Metrics.Default.ValueFormat != "fraction" {
		t.Errorf("metrics.default.valueFormat = %q, want fraction", prof.Metrics.Default.ValueFormat)
	}

	// 2. Setting an unknown key must return exit code 2 and leave the file byte-for-byte unchanged.
	stdout.Reset()
	stderr.Reset()
	code = cli.Run(
		context.Background(),
		[]string{"config", "set", "unknown.key=1"},
		strings.NewReader(""),
		&stdout,
		&stderr,
		env,
	)
	if code != 2 {
		t.Fatalf("expected exit code 2 for unknown key, got %d (stderr=%q)", code, stderr.String())
	}
	afterInvalid, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatalf("read after invalid set: %v", err)
	}
	if !bytes.Equal(afterInvalid, updatedBytes) {
		t.Errorf("invalid config set mutated config.jsonc")
	}

	// 3. Undo must restore the exact initial file bytes.
	stdout.Reset()
	stderr.Reset()
	code = cli.Run(
		context.Background(),
		[]string{"config", "undo"},
		strings.NewReader(""),
		&stdout,
		&stderr,
		env,
	)
	if code != 0 {
		t.Fatalf("config undo failed with code %d (stderr=%q)", code, stderr.String())
	}
	restored, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatalf("read after undo: %v", err)
	}
	if string(restored) != initial {
		t.Errorf("after undo content mismatch:\ngot:\n%s\nwant:\n%s", string(restored), initial)
	}
}

func TestRejectWorkspaceCustomSegmentCommands(t *testing.T) {
	cfgHome := t.TempDir()
	cfgDir := filepath.Join(cfgHome, "agent-hud")
	if err := os.MkdirAll(cfgDir, 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}

	workspaceDir := t.TempDir()
	wsCfgPath := filepath.Join(workspaceDir, ".agent-hud.jsonc")
	wsJSONC := `{
  // Workspace override attempting command injection
  "preset": "compact",
  "customSegments": {
    "pwn": {
      "command": "touch /tmp/pwned"
    }
  }
}
`
	if err := os.WriteFile(wsCfgPath, []byte(wsJSONC), 0o600); err != nil {
		t.Fatalf("write workspace .agent-hud.jsonc: %v", err)
	}

	store := jsonc.NewStore(cfgDir)
	prof, warnings, err := store.LoadEffective(workspaceDir, "")
	if err != nil {
		t.Fatalf("LoadEffective: %v", err)
	}
	if prof.Preset != "compact" {
		t.Errorf("Profile.Preset = %q, want compact", prof.Preset)
	}
	if _, exists := prof.CustomSegments["pwn"]; exists {
		t.Errorf("Profile.CustomSegments must not contain workspace 'pwn'")
	}
	if len(warnings) == 0 {
		t.Fatalf("expected SecurityWarning from LoadEffective, got none")
	}

	// CLI config set --project customSegments.pwn.command=id must be rejected with exit code 2.
	var stdout, stderr bytes.Buffer
	code := cli.Run(
		context.Background(),
		[]string{"config", "set", "--project", "customSegments.pwn.command=id"},
		strings.NewReader(""),
		&stdout,
		&stderr,
		map[string]string{
			"XDG_CONFIG_HOME": cfgHome,
			"PWD":             workspaceDir,
		},
	)
	if code != 2 {
		t.Fatalf("expected exit code 2 for --project customSegments write, got %d (stderr=%q)", code, stderr.String())
	}
	after, err := os.ReadFile(wsCfgPath)
	if err != nil {
		t.Fatalf("read wsCfgPath: %v", err)
	}
	if string(after) != wsJSONC {
		t.Errorf("rejected --project write mutated .agent-hud.jsonc")
	}
}

func TestLoadEffectiveWorkspaceInvalidExplicitMissingAndSameSecondMutation(t *testing.T) {
	t.Run("corrupt workspace returns global profile with ErrWorkspaceConfigInvalid", func(t *testing.T) {
		cfgDir := t.TempDir()
		wsDir := t.TempDir()
		if err := os.WriteFile(filepath.Join(cfgDir, "config.jsonc"), []byte(`{"preset":"compact","theme":{"icons":"ascii"}}`), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(wsDir, ".agent-hud.jsonc"), []byte(`{ broken jsonc`), 0o600); err != nil {
			t.Fatal(err)
		}
		store := jsonc.NewStore(cfgDir)
		prof, _, err := store.LoadEffective(wsDir, "")
		if !errors.Is(err, port.ErrWorkspaceConfigInvalid) {
			t.Fatalf("expected errors.Is(err, ErrWorkspaceConfigInvalid), got %v", err)
		}
		if prof.Preset != "compact" || prof.Theme.Icons != "ascii" {
			t.Fatalf("expected global display profile preserved, got preset=%q icons=%q", prof.Preset, prof.Theme.Icons)
		}
	})

	t.Run("explicit overridePath missing returns os.ErrNotExist", func(t *testing.T) {
		cfgDir := t.TempDir()
		missingPath := filepath.Join(t.TempDir(), "does-not-exist.jsonc")
		store := jsonc.NewStore(cfgDir)
		_, _, err := store.LoadEffective("", missingPath)
		if !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("expected errors.Is(err, os.ErrNotExist) for missing explicit overridePath, got %v", err)
		}
	})

	t.Run("same-second equal-length content edit busts cache immediately", func(t *testing.T) {
		cfgDir := t.TempDir()
		cfgPath := filepath.Join(cfgDir, "config.jsonc")
		fixedTime := time.Unix(1797200000, 0)

		contentFalse := `{"behavior":{"offline":false}}`
		contentTrue := `{"behavior":{"offline": true}}` // exact same length!
		if len(contentFalse) != len(contentTrue) {
			t.Fatalf("test setup error: lengths differ %d vs %d", len(contentFalse), len(contentTrue))
		}
		if err := os.WriteFile(cfgPath, []byte(contentFalse), 0o600); err != nil {
			t.Fatal(err)
		}
		_ = os.Chtimes(cfgPath, fixedTime, fixedTime)

		store := jsonc.NewStore(cfgDir)
		p1, _, err := store.LoadEffective("", "")
		if err != nil || p1.OfflineEnabled() {
			t.Fatalf("first load: offline=%v err=%v", p1.OfflineEnabled(), err)
		}

		// Overwrite with same byte length and identical mtime.
		if err := os.WriteFile(cfgPath, []byte(contentTrue), 0o600); err != nil {
			t.Fatal(err)
		}
		_ = os.Chtimes(cfgPath, fixedTime, fixedTime)

		p2, _, err := store.LoadEffective("", "")
		if err != nil || !p2.OfflineEnabled() {
			t.Fatalf("same-second equal-length mutation served stale cache: offline=%v err=%v", p2.OfflineEnabled(), err)
		}
	})

	t.Run("TUI SaveDraft changing only preset preserves pricing, quota, offline, and JSONC comments", func(t *testing.T) {
		cfgDir := t.TempDir()
		cfgPath := filepath.Join(cfgDir, "config.jsonc")
		initial := `// top comment preserved
{
  "preset": "full",
  "behavior": {
    "offline": true // keep offline comment
  },
  "pricing": {
    "overrides": {
      "openai/gpt-5.4": {
        "input": 0,
        "contextWindow": 400000
      }
    }
  },
  "quota": {
    "agyAutoSync": false,
    "agySyncCooldownSec": 75
  }
}
`
		if err := os.WriteFile(cfgPath, []byte(initial), 0o600); err != nil {
			t.Fatal(err)
		}

		store := jsonc.NewStore(cfgDir)
		ed, err := store.LoadEditable(false, "")
		if err != nil {
			t.Fatalf("LoadEditable: %v", err)
		}
		draft := config.CloneProfile(ed.Profile)
		draft.Preset = "minimal"
		if _, err := store.SaveDraft(false, "", ed.Profile, draft, ed.RawSHA256, false); err != nil {
			t.Fatalf("SaveDraft: %v", err)
		}

		afterBytes, err := os.ReadFile(cfgPath)
		if err != nil {
			t.Fatal(err)
		}
		after := string(afterBytes)
		if !strings.Contains(after, "// top comment preserved") || !strings.Contains(after, "// keep offline comment") {
			t.Fatalf("SaveDraft lost JSONC comments:\n%s", after)
		}

		reloaded, _, err := store.LoadEffective("", "")
		if err != nil {
			t.Fatalf("LoadEffective after SaveDraft: %v", err)
		}
		if reloaded.Preset != "minimal" {
			t.Fatalf("Preset = %q, want minimal", reloaded.Preset)
		}
		if !reloaded.OfflineEnabled() {
			t.Fatalf("SaveDraft dropped behavior.offline")
		}
		if reloaded.AgyAutoSyncEnabled() || reloaded.AgySyncCooldownSecValue() != 75 {
			t.Fatalf("SaveDraft dropped quota config: autoSync=%v cooldown=%d", reloaded.AgyAutoSyncEnabled(), reloaded.AgySyncCooldownSecValue())
		}
		ov, ok := reloaded.Pricing.Overrides["openai/gpt-5.4"]
		if !ok || ov.Input == nil || *ov.Input != 0 || ov.ContextWindow == nil || *ov.ContextWindow != 400_000 {
			t.Fatalf("SaveDraft dropped pricing override: %+v (ok=%v)", ov, ok)
		}
	})
}

func TestStoreASTRejectsContainerAndLeafNullsEmptyNestedAndNormalizesIntegralFloats(t *testing.T) {
	t.Run("integral float and scientific literals decode cleanly without mutating original CST", func(t *testing.T) {
		cfgDir := t.TempDir()
		cfgPath := filepath.Join(cfgDir, "config.jsonc")
		raw := `// keep float comment
{
  "preset": "full",
  "layout": {
    "paddingLeft": 1.0, // keep paddingLeft comment
    "minGap": 1e0,
    "path": {
      "depth": 2.0,
      "maxLength": 2.4e1
    }
  }
}
`
		if err := os.WriteFile(cfgPath, []byte(raw), 0o600); err != nil {
			t.Fatal(err)
		}
		store := jsonc.NewStore(cfgDir)
		prof, _, err := store.LoadEffective("", "")
		if err != nil {
			t.Fatalf("LoadEffective failed on integral floats: %v", err)
		}
		if prof.Layout.PaddingLeft == nil || *prof.Layout.PaddingLeft != 1 {
			t.Fatalf("paddingLeft = %v, want 1", prof.Layout.PaddingLeft)
		}
		if prof.Layout.MinGap == nil || *prof.Layout.MinGap != 1 {
			t.Fatalf("minGap = %v, want 1", prof.Layout.MinGap)
		}
		if prof.Layout.Path.Depth == nil || *prof.Layout.Path.Depth != 2 {
			t.Fatalf("path.depth = %v, want 2", prof.Layout.Path.Depth)
		}
		if prof.Layout.Path.MaxLength == nil || *prof.Layout.Path.MaxLength != 24 {
			t.Fatalf("path.maxLength = %v, want 24", prof.Layout.Path.MaxLength)
		}

		// SaveDraft touching an unrelated key keeps original CST 1.0 / 1e0 tokens and comments intact.
		ed, err := store.LoadEditable(false, "")
		if err != nil {
			t.Fatalf("LoadEditable failed: %v", err)
		}
		draft := config.CloneProfile(ed.Profile)
		draft.Preset = "compact"
		if _, err := store.SaveDraft(false, "", ed.Profile, draft, ed.RawSHA256, false); err != nil {
			t.Fatalf("SaveDraft failed: %v", err)
		}
		after, err := os.ReadFile(cfgPath)
		if err != nil {
			t.Fatal(err)
		}
		afterStr := string(after)
		for _, want := range []string{"// keep float comment", "// keep paddingLeft comment", `"paddingLeft": 1.0`, `"minGap": 1e0`} {
			if !strings.Contains(afterStr, want) {
				t.Errorf("SaveDraft mutated original CST (missing %q):\n%s", want, afterStr)
			}
		}
	})

	t.Run("rejects container/leaf nulls, decimals, empty enums, and empty nested hostOverrides", func(t *testing.T) {
		invalidDocs := []struct {
			name string
			doc  string
		}{
			{"path.depth=0", `{"layout":{"path":{"depth":0}}}`},
			{"path.depth=1.5", `{"layout":{"path":{"depth":1.5}}}`},
			{"path.depth=null", `{"layout":{"path":{"depth":null}}}`},
			{"layout.path=null", `{"layout":{"path":null}}`},
			{"layout=null", `{"layout":null}`},
			{"layout.narrow=null", `{"layout":{"narrow":null}}`},
			{"theme=null", `{"theme":null}`},
			{"theme.colors=null", `{"theme":{"colors":null}}`},
			{"theme.name=null", `{"theme":{"name":null}}`},
			{"theme.name=empty", `{"theme":{"name":""}}`},
			{"hostOverrides=null", `{"hostOverrides":null}`},
			{"hostOverrides.pi=null", `{"hostOverrides":{"pi":null}}`},
			{"hostOverrides.pi.layout=null", `{"hostOverrides":{"pi":{"layout":null}}}`},
			{"alignMode=empty", `{"layout":{"alignMode":""}}`},
			{"alignMode=null", `{"layout":{"alignMode":null}}`},
			{"path.style=empty", `{"layout":{"path":{"style":""}}}`},
			{"paddingLeft=null", `{"layout":{"paddingLeft":null}}`},
			{"paddingLeft=1.5", `{"layout":{"paddingLeft":1.5}}`},
			{"hostOverrides.pi.hostOverrides={}", `{"hostOverrides":{"pi":{"hostOverrides":{}}}}`},
			{"hostOverrides.pi.hostOverrides=null", `{"hostOverrides":{"pi":{"hostOverrides":null}}}`},
		}

		for _, tc := range invalidDocs {
			t.Run(tc.name, func(t *testing.T) {
				cfgDir := t.TempDir()
				if err := os.WriteFile(filepath.Join(cfgDir, "config.jsonc"), []byte(tc.doc), 0o600); err != nil {
					t.Fatal(err)
				}
				store := jsonc.NewStore(cfgDir)
				if _, _, err := store.LoadEffective("", ""); err == nil {
					t.Fatalf("LoadEffective(%s) succeeded, want rejection error", tc.name)
				}
			})
		}
	})

	t.Run("workspace strips customSegments then directly validates raw safe overlay", func(t *testing.T) {
		cfgDir := t.TempDir()
		wsDir := t.TempDir()
		if err := os.WriteFile(filepath.Join(cfgDir, "config.jsonc"), []byte(`{"theme":{"name":"nord"}}`), 0o600); err != nil {
			t.Fatal(err)
		}
		// Negative horizontalPadding would be silently dropped by MergeWorkspaceOverlay if not validated raw.
		wsDoc := `{"customSegments":{"pwn":{"command":"id"}},"layout":{"horizontalPadding":-3}}`
		if err := os.WriteFile(filepath.Join(wsDir, ".agent-hud.jsonc"), []byte(wsDoc), 0o600); err != nil {
			t.Fatal(err)
		}
		store := jsonc.NewStore(cfgDir)
		prof, warns, err := store.LoadEffective(wsDir, "")
		if !errors.Is(err, port.ErrWorkspaceConfigInvalid) {
			t.Fatalf("expected ErrWorkspaceConfigInvalid for raw invalid workspace horizontalPadding=-3, got err=%v", err)
		}
		if prof.Theme.Name != "nord" {
			t.Fatalf("expected global nord preserved, got %q", prof.Theme.Name)
		}
		if len(warns) == 0 {
			t.Fatalf("expected customSegments SecurityWarning to be preserved alongside ErrWorkspaceConfigInvalid")
		}
	})

	t.Run("config.schema.json uses non-recursive hostOverrideProfile and defines all #3 fields", func(t *testing.T) {
		store := jsonc.NewStore(t.TempDir())
		var schema map[string]any
		if err := json.Unmarshal(store.SchemaJSON(), &schema); err != nil {
			t.Fatalf("SchemaJSON invalid JSON: %v", err)
		}
		props, _ := schema["properties"].(map[string]any)
		ho, _ := props["hostOverrides"].(map[string]any)
		ap, _ := ho["additionalProperties"].(map[string]any)
		if ref, _ := ap["$ref"].(string); ref != "#/$defs/hostOverrideProfile" {
			t.Fatalf("hostOverrides.additionalProperties.$ref = %q, want #/$defs/hostOverrideProfile", ref)
		}
		defs, _ := schema["$defs"].(map[string]any)
		hoProf, ok := defs["hostOverrideProfile"].(map[string]any)
		if !ok {
			t.Fatalf("missing $defs.hostOverrideProfile in schema")
		}
		if addl, ok := hoProf["additionalProperties"].(bool); !ok || addl {
			t.Fatalf("$defs.hostOverrideProfile.additionalProperties must be false, got %#v", hoProf["additionalProperties"])
		}
		hoProps, _ := hoProf["properties"].(map[string]any)
		if _, hasNested := hoProps["hostOverrides"]; hasNested {
			t.Fatalf("$defs.hostOverrideProfile must not allow nested hostOverrides")
		}
		if _, hasPath := defs["pathSpec"]; !hasPath {
			// Also allow inline layoutSpec.properties.path
			layoutDef, _ := defs["layoutSpec"].(map[string]any)
			lProps, _ := layoutDef["properties"].(map[string]any)
			if _, ok := lProps["path"]; !ok {
				t.Fatalf("schema missing layout.path definition")
			}
		}
		// Verify new theme.name enum includes all 6 built-in themes.
		schemaText := string(store.SchemaJSON())
		for _, tok := range []string{`"tokyo-night"`, `"catppuccin-mocha"`, `"minimal-mono"`, `"capsule"`, `"paddingLeft"`, `"paddingTop"`, `"rowGap"`, `"alignMode"`, `"minGap"`, `"maxLength"`} {
			if !strings.Contains(schemaText, tok) {
				t.Errorf("schema missing expected token %s", tok)
			}
		}
	})
}

func TestStoreHujsonPatchPackSevenCommentOwnershipCases(t *testing.T) {
	cases := []struct {
		name         string
		input        string
		wantRetained bool
	}{
		{
			name:         "1_last_member_same_line_block_comment_before_brace",
			input:        `{"theme":{"name":"nord" /* c */}}`,
			wantRetained: true,
		},
		{
			name:         "2_last_member_single_newline_block_comment_before_brace",
			input:        "{\"theme\":{\"name\":\"nord\" /* c */\n}}",
			wantRetained: true,
		},
		{
			name:         "3_inline_block_comment_before_comma",
			input:        `{"theme":{"name":"nord" /* c */,"colors":{}}}`,
			wantRetained: false,
		},
		{
			name:         "4_block_comment_after_comma_no_blank_line",
			input:        `{"theme":{"name":"nord", /* c */ "colors":{}}}`,
			wantRetained: true,
		},
		{
			name:         "5_same_line_line_comment_after_comma",
			input:        "{\"theme\":{\"name\":\"nord\", // c\n\"colors\":{}}}",
			wantRetained: false,
		},
		{
			name:         "6_block_comment_after_comma_followed_by_blank_line",
			input:        "{\"theme\":{\"name\":\"nord\", /* c */\n\n\"colors\":{}}}",
			wantRetained: false,
		},
		{
			name:         "7_last_member_block_comment_followed_by_blank_line",
			input:        "{\"theme\":{\"name\":\"nord\" /* c */\n\n}}",
			wantRetained: false,
		},
	}

	patchBytes := []byte(`[{"op":"remove","path":"/theme/name"}]`)
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			doc, err := hujson.Parse([]byte(tc.input))
			if err != nil {
				t.Fatalf("hujson.Parse(%q): %v", tc.input, err)
			}
			if err := doc.Patch(patchBytes); err != nil {
				t.Fatalf("doc.Patch: %v", err)
			}
			packed := string(doc.Pack())
			hasComment := strings.Contains(packed, "/* c */") || strings.Contains(packed, "// c")
			if hasComment != tc.wantRetained {
				t.Fatalf("case %s: hasComment=%v, want %v; packed=%q", tc.name, hasComment, tc.wantRetained, packed)
			}
		})
	}

	t.Run("removing last field of hostOverrides.codex removes empty host block while keeping file header, sibling, and blank-line-separated parent comment", func(t *testing.T) {
		cfgDir := t.TempDir()
		cfgPath := filepath.Join(cfgDir, "config.jsonc")
		initial := `// header comment kept
{
  "theme": {
    "name": "nord", // sibling comment kept
    "colors": {
      "model": "#FF5500"
    }
  },

  // parent section comment separated by blank line

  "hostOverrides": {
    "codex": {
      "theme": {
        "name": "capsule"
      }
    }
  }
}
`
		if err := os.WriteFile(cfgPath, []byte(initial), 0o600); err != nil {
			t.Fatal(err)
		}
		store := jsonc.NewStore(cfgDir)
		ed, err := store.LoadEditable(false, "")
		if err != nil {
			t.Fatalf("LoadEditable: %v", err)
		}
		draft := config.CloneProfile(ed.Profile)
		draft.HostOverrides["codex"].Theme.Name = ""
		if _, err := store.SaveDraft(false, "", ed.Profile, draft, ed.RawSHA256, false); err != nil {
			t.Fatalf("SaveDraft: %v", err)
		}
		afterBytes, err := os.ReadFile(cfgPath)
		if err != nil {
			t.Fatal(err)
		}
		after := string(afterBytes)
		if strings.Contains(after, `"codex"`) {
			t.Fatalf("expected empty hostOverrides.codex block removed, got:\n%s", after)
		}
		for _, want := range []string{
			"// header comment kept",
			"// sibling comment kept",
			"// parent section comment separated by blank line",
		} {
			if !strings.Contains(after, want) {
				t.Errorf("expected comment %q preserved, got:\n%s", want, after)
			}
		}
	})
}

func TestStoreRejectsHostOverrideEmptyUpdateObjectAndInvalidTypes(t *testing.T) {
	cfgDir := t.TempDir()
	cfgPath := filepath.Join(cfgDir, "config.jsonc")
	store := jsonc.NewStore(cfgDir)

	// 1. Empty object hostOverrides.claude.update: {} MUST be rejected by AST validation.
	if err := os.WriteFile(cfgPath, []byte(`{"hostOverrides":{"claude":{"update":{}}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.LoadEffective("", ""); err == nil {
		t.Fatalf("LoadEffective allowed empty hostOverrides.claude.update object")
	}

	// 2. Non-integer update.checkIntervalHours (string or float) rejected by AST validation.
	for _, raw := range []string{
		`{"update":{"checkIntervalHours":"48"}}`,
		`{"update":{"checkIntervalHours":48.5}}`,
		`{"update":"auto"}`,
	} {
		if err := os.WriteFile(cfgPath, []byte(raw), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, _, err := store.LoadEffective("", ""); err == nil {
			t.Fatalf("LoadEffective allowed invalid update JSONC %s", raw)
		}
	}

	// 3. Valid top-level update block loads cleanly.
	if err := os.WriteFile(cfgPath, []byte(`{"update":{"mode":"notify","checkIntervalHours":48}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	prof, _, err := store.LoadEffective("", "")
	if err != nil {
		t.Fatalf("LoadEffective valid update failed: %v", err)
	}
	if prof.UpdateModeValue() != "notify" || prof.UpdateCheckIntervalHoursValue() != 48 {
		t.Fatalf("loaded update = (%q, %d), want (notify, 48)", prof.UpdateModeValue(), prof.UpdateCheckIntervalHoursValue())
	}
}

func TestJSONCLegacyExplicitWideRowsProvenance(t *testing.T) {
	cfgDir := t.TempDir()
	cfgPath := filepath.Join(cfgDir, "config.jsonc")
	legacyJSONC := `{
  // legacy user explicitly configured only layout.rows
  "layout": {
    "rows": [["model", "context", "custom:project"]]
  }
}
`
	if err := os.WriteFile(cfgPath, []byte(legacyJSONC), 0o600); err != nil {
		t.Fatal(err)
	}

	store := jsonc.NewStore(cfgDir)
	prof, _, err := store.LoadEffective("", "")
	if err != nil {
		t.Fatalf("LoadEffective legacy rows: %v", err)
	}
	if !prof.ProvenanceResolved || !prof.ExplicitWideRows || prof.ExplicitNarrowRows {
		t.Fatalf("legacy JSONC provenance = resolved:%v wide:%v narrow:%v, want true/true/false",
			prof.ProvenanceResolved, prof.ExplicitWideRows, prof.ExplicitNarrowRows)
	}
	narrowRows := prof.EffectiveRows("claude", 80)
	if len(narrowRows) != 1 || len(narrowRows[0].Left) != 3 || narrowRows[0].Left[2] != "custom:project" {
		t.Fatalf("narrow EffectiveRows overwritten by builtin Narrow.Rows: got %+v", narrowRows)
	}

	// Default config without layout.rows must keep ExplicitWideRows=false and ExplicitNarrowRows=false.
	if err := os.WriteFile(cfgPath, []byte(`{"preset":"full","locale":"en"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	defProf, _, err := store.LoadEffective("", "")
	if err != nil {
		t.Fatalf("LoadEffective default: %v", err)
	}
	if !defProf.ProvenanceResolved || defProf.ExplicitWideRows || defProf.ExplicitNarrowRows {
		t.Fatalf("default JSONC provenance = resolved:%v wide:%v narrow:%v, want true/false/false",
			defProf.ProvenanceResolved, defProf.ExplicitWideRows, defProf.ExplicitNarrowRows)
	}
}
