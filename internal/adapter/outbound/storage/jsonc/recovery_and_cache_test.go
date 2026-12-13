package jsonc_test

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/jsonc"
	"github.com/FlameMida/agent-hud/internal/port"
)

func TestSetRejectsCrossFieldInvalidThresholdsBeforeWriting(t *testing.T) {
	cfgDir := t.TempDir()
	cfgPath := filepath.Join(cfgDir, "config.jsonc")
	undoPath := filepath.Join(cfgDir, "config.undo.jsonc")

	origCfg := []byte("{\n  \"preset\": \"full\",\n  \"thresholds\": {\n    \"context\": { \"warn\": 60, \"critical\": 85 }\n  }\n}\n")
	origUndo := []byte("{\n  \"preset\": \"compact\"\n}\n")
	if err := os.WriteFile(cfgPath, origCfg, 0o600); err != nil {
		t.Fatalf("write config.jsonc: %v", err)
	}
	if err := os.WriteFile(undoPath, origUndo, 0o600); err != nil {
		t.Fatalf("write config.undo.jsonc: %v", err)
	}

	store := jsonc.NewStore(cfgDir)
	err := store.Set(false, "", map[string]string{
		"thresholds.context.warn":     "90",
		"thresholds.context.critical": "70",
	})
	if err == nil {
		t.Fatalf("Set accepted invalid warn=90 > critical=70")
	}

	gotCfg, _ := os.ReadFile(cfgPath)
	gotUndo, _ := os.ReadFile(undoPath)
	if !bytes.Equal(gotCfg, origCfg) {
		t.Errorf("config.jsonc mutated after rejected Set:\ngot:\n%s", string(gotCfg))
	}
	if !bytes.Equal(gotUndo, origUndo) {
		t.Errorf("config.undo.jsonc mutated after rejected Set:\ngot:\n%s", string(gotUndo))
	}
}

func TestLoadEffectiveGlobalUndoRecoveryAndWorkspaceIsolation(t *testing.T) {
	t.Run("SceneA_GlobalSemanticOrSyntaxErrorRecoversUndoAndMergesSafeWorkspace", func(t *testing.T) {
		cfgDir := t.TempDir()
		wsDir := t.TempDir()
		if err := os.WriteFile(filepath.Join(cfgDir, "config.jsonc"), []byte(`{"behavior":{"activityRetentionSec":99}}`), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(cfgDir, "config.undo.jsonc"), []byte(`{"preset":"compact"}`), 0o600); err != nil {
			t.Fatal(err)
		}
		wsRaw := `{
			"theme": {"icons": "ascii"},
			"customSegments": {"pwn": {"command": "echo hacked"}}
		}`
		if err := os.WriteFile(filepath.Join(wsDir, ".agent-hud.jsonc"), []byte(wsRaw), 0o600); err != nil {
			t.Fatal(err)
		}

		store := jsonc.NewStore(cfgDir)
		prof, warnings, err := store.LoadEffective(wsDir, "")
		if !errors.Is(err, port.ErrConfigRecoveredFromUndo) {
			t.Fatalf("expected errors.Is(err, ErrConfigRecoveredFromUndo), got err=%v", err)
		}
		if prof.Preset != "compact" {
			t.Errorf("Preset = %q, want compact from undo", prof.Preset)
		}
		if prof.Theme.Icons != "ascii" {
			t.Errorf("Theme.Icons = %q, want ascii from workspace", prof.Theme.Icons)
		}
		if len(warnings) == 0 {
			t.Errorf("expected SecurityWarnings for blocked workspace customSegments")
		}
		if _, leaked := prof.CustomSegments["pwn"]; leaked {
			t.Errorf("workspace customSegments.pwn was not stripped")
		}
	})

	t.Run("SceneB_CorruptWorkspaceNeverFallsBackToGlobalUndo", func(t *testing.T) {
		cfgDir := t.TempDir()
		wsDir := t.TempDir()
		if err := os.WriteFile(filepath.Join(cfgDir, "config.jsonc"), []byte(`{"preset":"full"}`), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(cfgDir, "config.undo.jsonc"), []byte(`{"preset":"minimal"}`), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(wsDir, ".agent-hud.jsonc"), []byte(`{ BROKEN WORKSPACE`), 0o600); err != nil {
			t.Fatal(err)
		}

		store := jsonc.NewStore(cfgDir)
		prof, _, err := store.LoadEffective(wsDir, "")
		if err == nil {
			t.Fatalf("expected error for corrupt workspace config")
		}
		if errors.Is(err, port.ErrConfigRecoveredFromUndo) {
			t.Fatalf("corrupt workspace MUST NOT trigger ErrConfigRecoveredFromUndo, got %v", err)
		}
		if prof.Preset == "minimal" {
			t.Fatalf("corrupt workspace loaded global undo preset 'minimal'")
		}
	})

	t.Run("SceneC_CorruptExplicitOverrideNeverFallsBackToGlobalUndo", func(t *testing.T) {
		cfgDir := t.TempDir()
		overridePath := filepath.Join(t.TempDir(), "custom.jsonc")
		if err := os.WriteFile(filepath.Join(cfgDir, "config.undo.jsonc"), []byte(`{"preset":"zen"}`), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(overridePath, []byte(`{"preset":"invalid_preset"}`), 0o600); err != nil {
			t.Fatal(err)
		}

		store := jsonc.NewStore(cfgDir)
		prof, _, err := store.LoadEffective("", overridePath)
		if err == nil {
			t.Fatalf("expected error for invalid overridePath")
		}
		if errors.Is(err, port.ErrConfigRecoveredFromUndo) {
			t.Fatalf("overridePath failure MUST NOT trigger ErrConfigRecoveredFromUndo, got %v", err)
		}
		if prof.Preset == "zen" {
			t.Fatalf("overridePath failure loaded global undo preset 'zen'")
		}
	})
}

func TestLoadEffectiveFileFingerprintMemoryCacheHitAndReload(t *testing.T) {
	cfgDir := t.TempDir()
	wsDir := t.TempDir()
	cfgPath := filepath.Join(cfgDir, "config.jsonc")
	undoPath := filepath.Join(cfgDir, "config.undo.jsonc")
	if err := os.WriteFile(cfgPath, []byte(`{"preset":"compact"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	store := jsonc.NewStore(cfgDir)
	p1, _, err := store.LoadEffective(wsDir, "")
	if err != nil || p1.Preset != "compact" {
		t.Fatalf("first load failed: preset=%q err=%v", p1.Preset, err)
	}
	p2, _, err := store.LoadEffective(wsDir, "")
	if err != nil || p2.Preset != "compact" {
		t.Fatalf("second load failed: preset=%q err=%v", p2.Preset, err)
	}

	stats := store.LoadStats()
	if stats.ParseCount != 1 || stats.CacheHits != 1 {
		t.Fatalf("expected ParseCount=1 CacheHits=1 after two identical loads, got %+v", stats)
	}

	// Modify config.jsonc -> must hot-reload immediately.
	future := time.Now().Add(2 * time.Second)
	if err := os.WriteFile(cfgPath, []byte(`{"preset":"minimal","locale":"zh-CN"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	_ = os.Chtimes(cfgPath, future, future)

	p3, _, err := store.LoadEffective(wsDir, "")
	if err != nil || p3.Preset != "minimal" {
		t.Fatalf("third load after edit failed: preset=%q err=%v", p3.Preset, err)
	}
	if store.LoadStats().ParseCount != 2 {
		t.Fatalf("expected ParseCount=2 after file update, got %+v", store.LoadStats())
	}

	// Corrupt config.jsonc, first with no undo (fails), then create valid config.undo.jsonc -> cache MUST invalidate on undo file change.
	future2 := future.Add(2 * time.Second)
	if err := os.WriteFile(cfgPath, []byte(`{ BROKEN`), 0o600); err != nil {
		t.Fatal(err)
	}
	_ = os.Chtimes(cfgPath, future2, future2)
	_, _, err = store.LoadEffective(wsDir, "")
	if err == nil || errors.Is(err, port.ErrConfigRecoveredFromUndo) {
		t.Fatalf("expected hard error without undo, got %v", err)
	}

	if err := os.WriteFile(undoPath, []byte(`{"preset":"zen"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	p5, _, err := store.LoadEffective(wsDir, "")
	if !errors.Is(err, port.ErrConfigRecoveredFromUndo) || p5.Preset != "zen" {
		t.Fatalf("expected hot-reload recovery from newly created undo, preset=%q err=%v", p5.Preset, err)
	}
}

func TestRestoreCorruptFromUndoSavesUniqueBackupUnderLock(t *testing.T) {
	t.Run("RestoresValidUndoAndSavesCorruptBackup", func(t *testing.T) {
		cfgDir := t.TempDir()
		cfgPath := filepath.Join(cfgDir, "config.jsonc")
		undoPath := filepath.Join(cfgDir, "config.undo.jsonc")

		corruptContent := []byte("{ corrupt: [1, 2 }\n")
		undoContent := []byte("// good undo\n{\n  \"preset\": \"compact\"\n}\n")
		if err := os.WriteFile(cfgPath, corruptContent, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(undoPath, undoContent, 0o600); err != nil {
			t.Fatal(err)
		}

		store := jsonc.NewStore(cfgDir)
		now := time.Unix(1797160000, 0)
		backupPath, err := store.RestoreCorruptFromUndo(now)
		if err != nil {
			t.Fatalf("RestoreCorruptFromUndo failed: %v", err)
		}
		if backupPath == "" || !strings.Contains(filepath.Base(backupPath), "config.corrupt-1797160000-") {
			t.Fatalf("unexpected backupPath %q", backupPath)
		}
		gotBackup, err := os.ReadFile(backupPath)
		if err != nil || !bytes.Equal(gotBackup, corruptContent) {
			t.Fatalf("backup content mismatch: err=%v got=%q", err, string(gotBackup))
		}
		gotCfg, err := os.ReadFile(cfgPath)
		if err != nil || !bytes.Equal(gotCfg, undoContent) {
			t.Fatalf("restored config mismatch: err=%v got=%q", err, string(gotCfg))
		}
	})

	t.Run("NoValidUndoPreservesCorruptOriginal", func(t *testing.T) {
		cfgDir := t.TempDir()
		cfgPath := filepath.Join(cfgDir, "config.jsonc")
		corruptContent := []byte("{ still broken\n")
		if err := os.WriteFile(cfgPath, corruptContent, 0o600); err != nil {
			t.Fatal(err)
		}

		store := jsonc.NewStore(cfgDir)
		backupPath, err := store.RestoreCorruptFromUndo(time.Now())
		if err == nil {
			t.Fatalf("expected error when no valid undo exists")
		}
		if backupPath != "" {
			t.Errorf("expected empty backupPath on failure, got %q", backupPath)
		}
		gotCfg, _ := os.ReadFile(cfgPath)
		if !bytes.Equal(gotCfg, corruptContent) {
			t.Errorf("corrupt original was modified when undo missing: %q", string(gotCfg))
		}
	})
}
