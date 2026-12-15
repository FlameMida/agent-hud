package jsonc_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/jsonc"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/paths"
	"github.com/FlameMida/agent-hud/internal/domain/config"
	"github.com/FlameMida/agent-hud/internal/port"
)

func TestApplyPatchAtomicSetUnsetOptimisticLockCrossScopeConcurrencyAndUndoSafety(t *testing.T) {
	tmp := t.TempDir()
	cfgDir := filepath.Join(tmp, "cfg")
	wsDir := filepath.Join(tmp, "ws")
	if err := os.MkdirAll(cfgDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(wsDir, 0o700); err != nil {
		t.Fatal(err)
	}
	store := jsonc.NewStore(cfgDir)

	// 1. First creation with CheckSHA256=true, ExpectedSHA256="" asserts file does not exist yet
	// and does NOT create an empty .undo.jsonc.
	firstRes, err := store.ApplyPatch(port.ConfigPatchRequest{
		Set:            map[string]string{"preset": "compact"},
		CheckSHA256:    true,
		ExpectedSHA256: "",
	})
	if err != nil {
		t.Fatalf("first ApplyPatch failed: %v", err)
	}
	if !firstRes.OK || !firstRes.Changed || firstRes.UndoAvailable || firstRes.NewSHA256 == "" {
		t.Fatalf("unexpected first ApplyPatch result: %+v", firstRes)
	}
	if store.HasUndo(false, "") {
		t.Fatalf("first creation must not create .undo.jsonc")
	}

	// Write commented config with hostOverrides.codex.theme.name and default thresholds.
	cfgPath := filepath.Join(cfgDir, "config.jsonc")
	commented := `// keep-top-comment
{
  // keep-preset-comment
  "preset": "full",
  "theme": {
    "name": "default"
  },
  "hostOverrides": {
    "codex": {
      "theme": {
        "name": "capsule"
      }
    }
  }
}
`
	if err := os.WriteFile(cfgPath, []byte(commented), 0o600); err != nil {
		t.Fatal(err)
	}
	ed, err := store.LoadEditable(false, "")
	if err != nil {
		t.Fatal(err)
	}
	s1 := ed.RawSHA256

	// 2. Single atomic transaction combining set + unset preserves comments and writes single .undo.jsonc.
	res, err := store.ApplyPatch(port.ConfigPatchRequest{
		Set:            map[string]string{"theme.name": "nord", "layout.paddingLeft": "3"},
		Unset:          []string{"hostOverrides.codex.theme.name"},
		CheckSHA256:    true,
		ExpectedSHA256: s1,
	})
	if err != nil {
		t.Fatalf("atomic set+unset failed: %v", err)
	}
	if !res.Changed || !res.UndoAvailable || res.PreviousSHA256 != s1 || res.NewSHA256 == s1 {
		t.Fatalf("unexpected atomic set+unset result: %+v", res)
	}
	afterRaw, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(afterRaw), "// keep-top-comment") || !strings.Contains(string(afterRaw), "// keep-preset-comment") {
		t.Fatalf("comments lost after ApplyPatch:\n%s", string(afterRaw))
	}
	undoPath := filepath.Join(cfgDir, "config.undo.jsonc")
	undoBytes, err := os.ReadFile(undoPath)
	if err != nil {
		t.Fatalf("read undo backup: %v", err)
	}
	if string(undoBytes) != commented {
		t.Fatalf("undo backup should match pre-edit commented doc")
	}

	// 3. Stale SHA returns ErrConfigConflict with zero write.
	_, err = store.ApplyPatch(port.ConfigPatchRequest{
		Set:            map[string]string{"theme.name": "capsule"},
		CheckSHA256:    true,
		ExpectedSHA256: s1,
	})
	if !errors.Is(err, port.ErrConfigConflict) {
		t.Fatalf("stale SHA error = %v, want ErrConfigConflict", err)
	}

	// 4. No-op patch returns Changed=false and does not overwrite .undo.jsonc.
	oldTime := time.Now().Add(-5 * time.Minute).Truncate(time.Second)
	if err := os.Chtimes(undoPath, oldTime, oldTime); err != nil {
		t.Fatal(err)
	}
	noopRes, err := store.ApplyPatch(port.ConfigPatchRequest{
		Set:            map[string]string{"theme.name": "nord"},
		CheckSHA256:    true,
		ExpectedSHA256: res.NewSHA256,
	})
	if err != nil {
		t.Fatalf("no-op ApplyPatch failed: %v", err)
	}
	if noopRes.Changed {
		t.Fatalf("expected Changed=false for no-op patch")
	}
	undoFI, err := os.Stat(undoPath)
	if err != nil {
		t.Fatal(err)
	}
	if !undoFI.ModTime().Equal(oldTime) {
		t.Fatalf("no-op patch overwrote .undo.jsonc")
	}

	// 5. Cross-host ResolveForHost validation:
	// (a) Global warn=70 + hostOverrides.codex.thresholds.context.critical=65 rejected.
	if _, err := store.ApplyPatch(port.ConfigPatchRequest{
		Set: map[string]string{
			"thresholds.context.warn":                         "70",
			"hostOverrides.codex.thresholds.context.critical": "65",
		},
	}); err == nil {
		t.Fatalf("expected cross-host inherited threshold conflict to fail")
	}

	// (b) Even when workspace sets valid critical=90, attempting to write invalid global host combo
	// (global.warn=70 + global.hostOverrides.codex.critical=65) MUST still fail independent global check.
	if _, err := store.ApplyPatch(port.ConfigPatchRequest{
		Project: true,
		CWD:     wsDir,
		Set:     map[string]string{"thresholds.context.critical": "90"},
	}); err != nil {
		t.Fatalf("setup workspace critical=90 failed: %v", err)
	}
	if _, err := store.ApplyPatch(port.ConfigPatchRequest{
		Project: false,
		CWD:     wsDir,
		Set: map[string]string{
			"thresholds.context.warn":                         "70",
			"hostOverrides.codex.thresholds.context.critical": "65",
		},
	}); err == nil {
		t.Fatalf("expected independent global 4-host check to reject invalid global host combo despite workspace critical=90")
	}

	// 6. Real concurrent cross-scope serialization test:
	// Starting from default 60/85, barrier ensures both goroutines pass their pre-check read
	// before contending on the fixed lock order (lifecycle-config.flock -> config.jsonc.lock -> .agent-hud.jsonc.lock).
	// Exactly one succeeds and one fails, and final merged config always satisfies warn <= critical.
	t.Run("cross_scope_concurrent_serialization", func(t *testing.T) {
		cTmp := t.TempDir()
		cCfgDir := filepath.Join(cTmp, "cfg")
		cWsDir := filepath.Join(cTmp, "ws")
		if err := os.MkdirAll(cCfgDir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(cWsDir, 0o700); err != nil {
			t.Fatal(err)
		}
		cStore := jsonc.NewStore(cCfgDir)

		var arrived atomic.Int32
		release := make(chan struct{})
		cStore.SetBeforeLockHook(func(_ bool) {
			if arrived.Add(1) == 2 {
				close(release)
			}
			<-release
		})

		var wg sync.WaitGroup
		wg.Add(2)
		var errGlobal, errProject error
		go func() {
			defer wg.Done()
			_, errGlobal = cStore.ApplyPatch(port.ConfigPatchRequest{
				Project: false,
				CWD:     cWsDir,
				Set:     map[string]string{"thresholds.context.warn": "70"},
			})
		}()
		go func() {
			defer wg.Done()
			_, errProject = cStore.ApplyPatch(port.ConfigPatchRequest{
				Project: true,
				CWD:     cWsDir,
				Set:     map[string]string{"thresholds.context.critical": "65"},
			})
		}()
		wg.Wait()
		cStore.SetBeforeLockHook(nil)

		succeeded := 0
		if errGlobal == nil {
			succeeded++
		}
		if errProject == nil {
			succeeded++
		}
		if succeeded != 1 {
			t.Fatalf("expected exactly 1 concurrent patch to succeed, got %d (errGlobal=%v, errProject=%v)", succeeded, errGlobal, errProject)
		}
		eff, _, lErr := cStore.LoadEffective(cWsDir, "")
		if lErr != nil {
			t.Fatalf("final merged config invalid after concurrent serialization: %v", lErr)
		}
		for _, h := range []string{"claude", "agy", "pi", "codex"} {
			resolved := config.ResolveForHost(eff, h)
			th := resolved.EffectiveThresholds()
			if th.Context.Warn > th.Context.Critical {
				t.Fatalf("host %s violated warn<=critical: %.1f > %.1f", h, th.Context.Warn, th.Context.Critical)
			}
		}
	})

	// 7. Write failure on target restores original .undo.jsonc intact.
	origUndo, err := os.ReadFile(undoPath)
	if err != nil {
		t.Fatal(err)
	}
	store.SetWriteFileHook(func(path string, _ []byte) error {
		if path == cfgPath {
			return errors.New("injected disk full")
		}
		return nil
	})
	_, err = store.ApplyPatch(port.ConfigPatchRequest{
		Set: map[string]string{"theme.name": "tokyo-night"},
	})
	store.SetWriteFileHook(nil)
	if err == nil {
		t.Fatalf("expected injected write failure")
	}
	afterFailUndo, err := os.ReadFile(undoPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(afterFailUndo) != string(origUndo) {
		t.Fatalf("undo backup was not restored after target write failure")
	}

	// 8. Exclusive lifecycle-config.flock blocks ApplyPatch, Set, Unset, Undo, Reset, SaveDraft, and RestoreCorruptFromUndo
	// with port.ErrUninstallInProgress and zero writes.
	lockPath := paths.LifecycleConfigLockPath(cfgDir)
	unlockEx, acquired, lErr := paths.TryAcquireFileLock(lockPath)
	if lErr != nil || !acquired {
		t.Fatalf("acquire exclusive lifecycle-config.flock failed: ok=%v err=%v", acquired, lErr)
	}
	defer unlockEx()

	if _, err := store.ApplyPatch(port.ConfigPatchRequest{Set: map[string]string{"theme.name": "capsule"}}); !errors.Is(err, port.ErrUninstallInProgress) {
		t.Fatalf("ApplyPatch under LOCK_EX = %v, want ErrUninstallInProgress", err)
	}
	if err := store.Set(false, "", map[string]string{"theme.name": "capsule"}); !errors.Is(err, port.ErrUninstallInProgress) {
		t.Fatalf("Set under LOCK_EX = %v, want ErrUninstallInProgress", err)
	}
	if err := store.Unset(false, "", []string{"theme.name"}); !errors.Is(err, port.ErrUninstallInProgress) {
		t.Fatalf("Unset under LOCK_EX = %v, want ErrUninstallInProgress", err)
	}
	if err := store.Undo(false, ""); !errors.Is(err, port.ErrUninstallInProgress) {
		t.Fatalf("Undo under LOCK_EX = %v, want ErrUninstallInProgress", err)
	}
	if err := store.Reset(false, ""); !errors.Is(err, port.ErrUninstallInProgress) {
		t.Fatalf("Reset under LOCK_EX = %v, want ErrUninstallInProgress", err)
	}
	if _, err := store.RestoreCorruptFromUndo(time.Now()); !errors.Is(err, port.ErrUninstallInProgress) {
		t.Fatalf("RestoreCorruptFromUndo under LOCK_EX = %v, want ErrUninstallInProgress", err)
	}

	// Undo with no backup wraps ErrNoUndoBackup.
	emptyStore := jsonc.NewStore(filepath.Join(tmp, "empty-cfg"))
	if err := emptyStore.Undo(false, ""); !errors.Is(err, port.ErrNoUndoBackup) {
		t.Fatalf("Undo without backup = %v, want ErrNoUndoBackup", err)
	}
}

func TestApplyPatchRejectsProjectCustomSegmentsAliasesValidParentChildAndDryRunZeroWrite(t *testing.T) {
	tmp := t.TempDir()
	cfgDir := filepath.Join(tmp, "cfg")
	wsDir := filepath.Join(tmp, "ws")
	if err := os.MkdirAll(wsDir, 0o700); err != nil {
		t.Fatal(err)
	}
	store := jsonc.NewStore(cfgDir)

	t.Run("rejects_project_customSegments", func(t *testing.T) {
		_, err := store.ApplyPatch(port.ConfigPatchRequest{
			Project: true,
			CWD:     wsDir,
			Set:     map[string]string{"customSegments.bad.command": "echo hi"},
		})
		if err == nil || !strings.Contains(strings.ToLower(err.Error()), "security") {
			t.Fatalf("expected --project customSegments security error, got %v", err)
		}
	})

	t.Run("rejects_normalized_path_aliases", func(t *testing.T) {
		_, err := store.ApplyPatch(port.ConfigPatchRequest{
			Set: map[string]string{
				"layout.paddingLeft":  "2",
				"/layout/paddingLeft": "3",
			},
		})
		if err == nil || (!strings.Contains(strings.ToLower(err.Error()), "duplicate") && !strings.Contains(strings.ToLower(err.Error()), "alias") && !strings.Contains(strings.ToLower(err.Error()), "overlap")) {
			t.Fatalf("expected path alias collision error, got %v", err)
		}
	})

	t.Run("rejects_valid_parent_child_overlap", func(t *testing.T) {
		_, err := store.ApplyPatch(port.ConfigPatchRequest{
			Set:   map[string]string{"layout.path.style": "fish"},
			Unset: []string{"layout.path"},
		})
		if err == nil || !strings.Contains(strings.ToLower(err.Error()), "overlap") {
			t.Fatalf("expected parent-child overlap error (layout.path vs layout.path.style), got %v", err)
		}
	})

	t.Run("dry_run_zero_files_zero_locks", func(t *testing.T) {
		dryCfgDir := filepath.Join(tmp, "dry-cfg")
		dryWsDir := filepath.Join(tmp, "dry-ws")
		if err := os.MkdirAll(dryWsDir, 0o700); err != nil {
			t.Fatal(err)
		}
		dryStore := jsonc.NewStore(dryCfgDir)
		res, err := dryStore.ApplyPatch(port.ConfigPatchRequest{
			Project: true,
			CWD:     dryWsDir,
			Set:     map[string]string{"theme.name": "capsule"},
			DryRun:  true,
		})
		if err != nil {
			t.Fatalf("DryRun ApplyPatch failed: %v", err)
		}
		if !res.OK || !res.DryRun || res.EffectiveProfile == nil || res.EffectiveProfile.Theme.Name != "capsule" {
			t.Fatalf("unexpected DryRun result: %+v", res)
		}
		if _, err := os.Stat(dryCfgDir); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("DryRun created config dir %s", dryCfgDir)
		}
		entries, err := os.ReadDir(dryWsDir)
		if err != nil {
			t.Fatal(err)
		}
		if len(entries) != 0 {
			t.Fatalf("DryRun created files/locks in workspace dir: %v", entries)
		}
	})
}
