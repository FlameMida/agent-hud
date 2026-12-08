package jsonc

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/FlameMida/agent-hud/internal/domain/config"
	"github.com/FlameMida/agent-hud/internal/port"
)

func TestOptimisticLockConflictForceSaveAndCommentPreservation(t *testing.T) {
	t.Run("conflict detection, force save preserving comments, undo, and explicit empty hideSegments", func(t *testing.T) {
		cfgDir := t.TempDir()
		store := NewStore(cfgDir)
		cfgPath := filepath.Join(cfgDir, "config.jsonc")
		undoPath := filepath.Join(cfgDir, "config.undo.jsonc")

		initial := `// 中文头注释：用户手写配置
{
  // 预设注释
  "preset": "full", // 行内注释

  "layout": {
    "rows": [
      ["status", "model", "context"]
    ]
  },
  "hostOverrides": {
    "codex": {
      "preset": "minimal"
    }
  }
}
`
		if err := os.WriteFile(cfgPath, []byte(initial), 0o600); err != nil {
			t.Fatal(err)
		}

		ed, err := store.LoadEditable(false, "")
		if err != nil {
			t.Fatalf("LoadEditable failed: %v", err)
		}
		if !ed.Exists || ed.RawSHA256 == "" || ed.Scope != "global" {
			t.Fatalf("unexpected EditableConfig metadata: %+v", ed)
		}
		sha1 := ed.RawSHA256

		// Simulate external concurrent edit changing disk content to sha2.
		external := strings.Replace(initial, `"preset": "full"`, `"preset": "compact"`, 1)
		if err := os.WriteFile(cfgPath, []byte(external), 0o600); err != nil {
			t.Fatal(err)
		}

		draft := ed.Profile
		draft.Metrics.Modules = map[string]config.MetricDisplaySpec{
			"quota": {BarStyle: "blocks"},
		}
		draft.HostOverrides = nil
		draft.Layout.Narrow.HideSegments = []string{}

		// force=false with stale sha1 MUST fail with port.ErrConfigConflict without altering disk.
		if _, err := store.SaveDraft(false, "", ed.Profile, draft, sha1, false); !errors.Is(err, port.ErrConfigConflict) {
			t.Fatalf("expected port.ErrConfigConflict, got: %v", err)
		}
		afterConflict, err := os.ReadFile(cfgPath)
		if err != nil {
			t.Fatal(err)
		}
		if string(afterConflict) != external {
			t.Fatalf("disk file mutated on conflict!\nwant:\n%s\ngot:\n%s", external, string(afterConflict))
		}

		// force=true MUST back up sha2 verbatim to .undo.jsonc, preserve comments/blank lines/shorthand rows,
		// apply diff to match draft, and return new sha.
		sha3, err := store.SaveDraft(false, "", ed.Profile, draft, sha1, true)
		if err != nil {
			t.Fatalf("force SaveDraft failed: %v", err)
		}
		if sha3 == "" || sha3 == sha1 {
			t.Fatalf("expected fresh non-empty sha3, got %q", sha3)
		}

		savedBytes, err := os.ReadFile(cfgPath)
		if err != nil {
			t.Fatal(err)
		}
		saved := string(savedBytes)
		for _, want := range []string{
			"// 中文头注释：用户手写配置",
			"// 预设注释",
			"// 行内注释",
			"\n\n",
			`["status", "model", "context"]`,
			`"blocks"`,
			`"hideSegments": []`,
		} {
			if !strings.Contains(saved, want) {
				t.Fatalf("saved JSONC missing %q:\n%s", want, saved)
			}
		}
		if strings.Contains(saved, `"codex"`) {
			t.Fatalf("expected hostOverrides.codex to be removed, got:\n%s", saved)
		}

		// Reload effective config: hideSegments MUST stay empty rather than falling back to full preset default.
		eff, _, err := store.LoadEffective("", "")
		if err != nil {
			t.Fatalf("LoadEffective failed: %v", err)
		}
		if len(eff.Layout.Narrow.HideSegments) != 0 {
			t.Fatalf("expected effective hideSegments to be empty, got %v", eff.Layout.Narrow.HideSegments)
		}
		if eff.MetricSpecFor("quota").BarStyle != "blocks" {
			t.Fatalf("expected quota barStyle=blocks, got %+v", eff.MetricSpecFor("quota"))
		}

		// Undo backup MUST equal external (sha2) byte-for-byte, and Undo restores it.
		undoBytes, err := os.ReadFile(undoPath)
		if err != nil {
			t.Fatalf("read undo backup failed: %v", err)
		}
		if string(undoBytes) != external {
			t.Fatalf("undo backup does not match sha2 disk bytes!\nwant:\n%s\ngot:\n%s", external, string(undoBytes))
		}
		if err := store.Undo(false, ""); err != nil {
			t.Fatalf("Undo failed: %v", err)
		}
		restoredBytes, err := os.ReadFile(cfgPath)
		if err != nil {
			t.Fatal(err)
		}
		if string(restoredBytes) != external {
			t.Fatalf("Undo did not restore sha2 byte-for-byte")
		}
	})

	t.Run("force save rebuilds valid JSONC when disk file became corrupt and backs up corrupt bytes", func(t *testing.T) {
		cfgDir := t.TempDir()
		store := NewStore(cfgDir)
		cfgPath := filepath.Join(cfgDir, "config.jsonc")
		undoPath := filepath.Join(cfgDir, "config.undo.jsonc")

		corrupt := "{ broken jsonc !!!"
		if err := os.WriteFile(cfgPath, []byte(corrupt), 0o600); err != nil {
			t.Fatal(err)
		}

		draft := config.Profile{Preset: "minimal", Locale: "zh-CN"}
		if _, err := store.SaveDraft(false, "", config.Profile{}, draft, "stale-sha", true); err != nil {
			t.Fatalf("force SaveDraft on corrupt disk failed: %v", err)
		}

		undoBytes, err := os.ReadFile(undoPath)
		if err != nil {
			t.Fatal(err)
		}
		if string(undoBytes) != corrupt {
			t.Fatalf("expected corrupt bytes backed up to undo, got %q", string(undoBytes))
		}
		rebuilt, err := store.LoadEditable(false, "")
		if err != nil {
			t.Fatalf("rebuilt config should parse cleanly, got: %v", err)
		}
		if rebuilt.Profile.Preset != "minimal" || rebuilt.Profile.Locale != "zh-CN" || rebuilt.Profile.Schema == "" {
			t.Fatalf("unexpected rebuilt profile: %+v", rebuilt.Profile)
		}
	})

	t.Run("first-time nonexistent file detects concurrent creation conflict and project forbids customSegments", func(t *testing.T) {
		cfgDir := t.TempDir()
		cwd := t.TempDir()
		store := NewStore(cfgDir)

		ed, err := store.LoadEditable(false, "")
		if err != nil {
			t.Fatalf("LoadEditable on nonexistent file failed: %v", err)
		}
		if ed.Exists || ed.RawSHA256 != "" {
			t.Fatalf("expected nonexistent EditableConfig with empty sha, got %+v", ed)
		}

		// External process creates config.jsonc before our SaveDraft.
		cfgPath := filepath.Join(cfgDir, "config.jsonc")
		if err := os.WriteFile(cfgPath, []byte(`{"preset":"zen"}`+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := store.SaveDraft(false, "", config.Profile{}, config.Profile{Preset: "compact"}, "", false); !errors.Is(err, port.ErrConfigConflict) {
			t.Fatalf("expected conflict when file was created concurrently, got: %v", err)
		}

		// Project scope MUST reject customSegments and not create .agent-hud.jsonc.
		badProj := config.Profile{
			CustomSegments: map[string]config.CustomSegmentSpec{
				"pwn": {Command: "echo nope"},
			},
		}
		if _, err := store.SaveDraft(true, cwd, config.Profile{}, badProj, "", false); err == nil {
			t.Fatalf("expected security policy error for project customSegments")
		}
		if _, err := os.Stat(filepath.Join(cwd, ".agent-hud.jsonc")); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("project config file should not have been created on rejected save")
		}
	})
}
