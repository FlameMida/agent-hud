package paths_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/paths"
	"github.com/FlameMida/agent-hud/internal/port"
)

func TestBinaryManager_CommitStagedBinaryTwoTierLocksAttemptAndTxRecovery(t *testing.T) {
	ctx := context.Background()
	binName := "agent-hud"
	stageExt := ".bin"
	if runtime.GOOS == "windows" {
		binName = "agent-hud.exe"
		stageExt = ".exe"
	}

	makeEnv := func(t *testing.T) (map[string]string, string, string) {
		t.Helper()
		tmp := t.TempDir()
		dd := filepath.Join(tmp, "data")
		cd := filepath.Join(tmp, "cache")
		_ = os.MkdirAll(filepath.Join(dd, "bin"), 0o700)
		_ = os.MkdirAll(filepath.Join(cd, "update-stage"), 0o700)
		return map[string]string{
			"HOME":               tmp,
			"AGENT_HUD_DATA_DIR": dd,
			"XDG_CACHE_HOME":     cd,
		}, dd, filepath.Join(cd, "agent-hud", "update-stage")
	}

	sha := func(b []byte) string {
		s := sha256.Sum256(b)
		return hex.EncodeToString(s[:])
	}

	installStable := func(t *testing.T, dd string, body []byte, genID string) string {
		t.Helper()
		binDir := filepath.Join(dd, "bin")
		bp := filepath.Join(binDir, binName)
		if err := os.WriteFile(bp, body, 0o755); err != nil {
			t.Fatal(err)
		}
		mb, _ := json.Marshal(paths.ManagedBinaryMetadata{
			SchemaVersion:   1,
			BinaryName:      binName,
			SHA256:          sha(body),
			InstalledAtUnix: 1700000000,
			PublishGenID:    genID,
		})
		if err := os.WriteFile(filepath.Join(binDir, ".agent-hud-managed.json"), mb, 0o600); err != nil {
			t.Fatal(err)
		}
		return bp
	}

	// 1. CheckUpdateEligibility rejects relative DataDir, repo overlap, symlink slot, unmanaged binary; accepts managed.
	t.Run("check_update_eligibility", func(t *testing.T) {
		mgr := paths.NewBinaryManager()
		if reason, ok := mgr.CheckUpdateEligibility(map[string]string{"AGENT_HUD_DATA_DIR": "relative/dir"}); ok || reason != "invalid_data_dir" {
			t.Fatalf("relative DataDir: got (%q, %v), want (invalid_data_dir, false)", reason, ok)
		}

		env, dd, _ := makeEnv(t)
		if reason, ok := mgr.CheckUpdateEligibility(env); ok || reason != "stable_binary_missing" {
			t.Fatalf("missing stable: got (%q, %v), want (stable_binary_missing, false)", reason, ok)
		}

		bp := installStable(t, dd, []byte("v2.0.2"), "1111111111111111")
		if reason, ok := mgr.CheckUpdateEligibility(env); !ok || reason != "" {
			t.Fatalf("managed stable: got (%q, %v), want ('', true)", reason, ok)
		}

		// Repo overlap rejected
		goMod := filepath.Join(dd, "go.mod")
		_ = os.WriteFile(goMod, []byte("module test\n"), 0o600)
		if reason, ok := mgr.CheckUpdateEligibility(env); ok || reason != "repo_overlap" {
			t.Fatalf("repo overlap: got (%q, %v), want (repo_overlap, false)", reason, ok)
		}
		_ = os.Remove(goMod)

		// Tampered/unmanaged binary rejected
		_ = os.WriteFile(bp, []byte("unmanaged-replaced"), 0o755)
		if reason, ok := mgr.CheckUpdateEligibility(env); ok || reason != "unmanaged_binary" {
			t.Fatalf("unmanaged binary: got (%q, %v), want (unmanaged_binary, false)", reason, ok)
		}

		// Symlink slot rejected
		if runtime.GOOS != "windows" {
			_ = os.Remove(bp)
			_ = os.Symlink("/bin/sh", bp)
			if reason, ok := mgr.CheckUpdateEligibility(env); ok || reason != "unmanaged_binary" {
				t.Fatalf("symlink slot: got (%q, %v), want (unmanaged_binary, false)", reason, ok)
			}
		}
	})

	// 2. L1a LOCK_EX returns ErrUninstallInProgress with zero changes to bin/.
	t.Run("l1a_ex_blocks_commit_with_zero_changes", func(t *testing.T) {
		env, dd, _ := makeEnv(t)
		oldBody := []byte("old-2.0.2")
		bp := installStable(t, dd, oldBody, "1111111111111111")
		stageDir := filepath.Join(paths.CacheDir(env), "update-stage")
		_ = os.MkdirAll(stageDir, 0o700)
		newBody := []byte("new-2.0.3")
		stagedBin := filepath.Join(stageDir, fmt.Sprintf(".stage-%d-1700000000-bbbbbbbb%s", os.Getpid(), stageExt))
		_ = os.WriteFile(stagedBin, newBody, 0o700)

		uL1a, acq, err := paths.TryAcquireFileLock(paths.LifecycleDataLockPath(env))
		if err != nil || !acq {
			t.Fatalf("lock L1a EX: %v", err)
		}
		defer uL1a()

		mgr := paths.NewBinaryManager(paths.WithVersionProbeFn(func(context.Context, string) (string, error) {
			return "agent-hud 2.0.2", nil
		}))
		_, err = mgr.CommitStagedBinary(ctx, port.BinaryCommitRequest{
			AttemptID:         "att1",
			StagedPath:        stagedBin,
			ExpectedSHA256:    sha(newBody),
			TargetVersion:     "2.0.3",
			Env:               env,
			AcquireUpdateLock: func() (func(), bool, error) { return func() {}, true, nil },
			VerifyAttempt:     func() (bool, error) { return true, nil },
		})
		if !errors.Is(err, port.ErrUninstallInProgress) {
			t.Fatalf("expected ErrUninstallInProgress under L1a EX, got %v", err)
		}
		if got, _ := os.ReadFile(bp); string(got) != string(oldBody) {
			t.Fatalf("bin was modified under L1a EX!")
		}
	})

	// 3. Stage 1->2 slot replacement with third-party script -> unmanaged_binary, ZERO exec, ZERO overwrite!
	t.Run("slot_replaced_by_third_party_before_stage2_zero_exec_zero_overwrite", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("POSIX executable script marker test runs on Unix")
		}
		env, dd, _ := makeEnv(t)
		bp := installStable(t, dd, []byte("old-2.0.2"), "1111111111111111")
		stageDir := filepath.Join(paths.CacheDir(env), "update-stage")
		_ = os.MkdirAll(stageDir, 0o700)
		newBody := []byte("#!/bin/sh\necho 'agent-hud 2.0.3'\n")
		stagedBin := filepath.Join(stageDir, fmt.Sprintf(".stage-%d-1700000000-bbbbbbbb.bin", os.Getpid()))
		_ = os.WriteFile(stagedBin, newBody, 0o700)

		// Stage 1 eligibility passes!
		mgr := paths.NewBinaryManager()
		if _, ok := mgr.CheckUpdateEligibility(env); !ok {
			t.Fatalf("expected Stage 1 eligibility true")
		}

		// Between Stage 1 and Stage 2, third-party overwrites stable slot with an executable script!
		marker := filepath.Join(dd, "FOREIGN_EXECUTED")
		foreignScript := []byte("#!/bin/sh\ntouch '" + marker + "'\necho 'agent-hud 2.0.2'\n")
		_ = os.WriteFile(bp, foreignScript, 0o755)

		var probeCalled atomic.Int32
		mgr2 := paths.NewBinaryManager(paths.WithVersionProbeFn(func(ctx context.Context, p string) (string, error) {
			probeCalled.Add(1)
			return "agent-hud 2.0.2", nil
		}))
		res, err := mgr2.CommitStagedBinary(ctx, port.BinaryCommitRequest{
			AttemptID:         "att2",
			StagedPath:        stagedBin,
			ExpectedSHA256:    sha(newBody),
			TargetVersion:     "2.0.3",
			Env:               env,
			AcquireUpdateLock: func() (func(), bool, error) { return func() {}, true, nil },
			VerifyAttempt:     func() (bool, error) { return true, nil },
		})
		if err == nil || res.Action != "failed" || res.Reason != "unmanaged_binary" {
			t.Fatalf("expected failed/unmanaged_binary, got (%+v, %v)", res, err)
		}
		if probeCalled.Load() != 0 {
			t.Fatalf("third-party binary version probe called %d times, want STRICTLY 0", probeCalled.Load())
		}
		if _, sErr := os.Lstat(marker); !os.IsNotExist(sErr) {
			t.Fatalf("third-party script was executed!")
		}
		if got, _ := os.ReadFile(bp); string(got) != string(foreignScript) {
			t.Fatalf("third-party binary was overwritten!")
		}
	})

	// 4. VerifyAttempt mismatch -> skipped; diskVer >= targetVer -> up_to_date; OnCommitted StateSaveErr
	//    keeps committed binary AND cleans BOTH distinct-basename staged files (.arc + .bin) inside locks!
	t.Run("attempt_mismatch_anti_downgrade_and_state_save_err_cleans_distinct_stage_files", func(t *testing.T) {
		env, dd, _ := makeEnv(t)
		oldBody := []byte("old-2.0.2")
		bp := installStable(t, dd, oldBody, "1111111111111111")
		stageDir := filepath.Join(paths.CacheDir(env), "update-stage")
		_ = os.MkdirAll(stageDir, 0o700)
		newBody := []byte("new-2.0.3")
		stagedArc := filepath.Join(stageDir, fmt.Sprintf(".stage-%d-1700000000-aaaaaaaa.arc", os.Getpid()))
		stagedBin := filepath.Join(stageDir, fmt.Sprintf(".stage-%d-1700000000-bbbbbbbb%s", os.Getpid(), stageExt))
		_ = os.WriteFile(stagedArc, []byte("archive-bytes"), 0o600)
		_ = os.WriteFile(stagedBin, newBody, 0o700)

		diskVer := "agent-hud 2.0.2"
		mgr := paths.NewBinaryManager(paths.WithVersionProbeFn(func(context.Context, string) (string, error) {
			return diskVer, nil
		}))

		// VerifyAttempt == false -> skipped
		resSkip, err := mgr.CommitStagedBinary(ctx, port.BinaryCommitRequest{
			AttemptID:         "att-skip",
			StagedArchivePath: stagedArc,
			StagedPath:        stagedBin,
			ExpectedSHA256:    sha(newBody),
			TargetVersion:     "2.0.3",
			Env:               env,
			AcquireUpdateLock: func() (func(), bool, error) { return func() {}, true, nil },
			VerifyAttempt:     func() (bool, error) { return false, nil },
		})
		if err != nil || resSkip.Action != "skipped" {
			t.Fatalf("VerifyAttempt=false got (%+v, %v), want skipped", resSkip, err)
		}

		// diskVer >= targetVer -> up_to_date (zero overwrite)
		diskVer = "agent-hud 2.0.4"
		resUp, err := mgr.CommitStagedBinary(ctx, port.BinaryCommitRequest{
			AttemptID:         "att-up",
			StagedArchivePath: stagedArc,
			StagedPath:        stagedBin,
			ExpectedSHA256:    sha(newBody),
			TargetVersion:     "2.0.3",
			Env:               env,
			AcquireUpdateLock: func() (func(), bool, error) { return func() {}, true, nil },
			VerifyAttempt:     func() (bool, error) { return true, nil },
		})
		if err != nil || resUp.Action != "up_to_date" {
			t.Fatalf("diskVer>=targetVer got (%+v, %v), want up_to_date", resUp, err)
		}
		if got, _ := os.ReadFile(bp); string(got) != string(oldBody) {
			t.Fatalf("up_to_date overwrote binary!")
		}

		// Happy commit where OnCommitted fails (StateSaveErr): binary stays committed AND BOTH distinct staged files deleted!
		diskVer = "agent-hud 2.0.2"
		stateErr := errors.New("simulated update.json save error")
		resOK, err := mgr.CommitStagedBinary(ctx, port.BinaryCommitRequest{
			AttemptID:         "att-ok",
			StagedArchivePath: stagedArc,
			StagedPath:        stagedBin,
			ExpectedSHA256:    sha(newBody),
			TargetVersion:     "2.0.3",
			Env:               env,
			AcquireUpdateLock: func() (func(), bool, error) { return func() {}, true, nil },
			VerifyAttempt:     func() (bool, error) { return true, nil },
			OnCommitted:       func() error { return stateErr },
		})
		if err != nil || resOK.Action != "updated" || !errors.Is(resOK.StateSaveErr, stateErr) {
			t.Fatalf("commit with OnCommitted err got (%+v, %v), want Action=updated + StateSaveErr", resOK, err)
		}
		if got, _ := os.ReadFile(bp); string(got) != string(newBody) {
			t.Fatalf("committed binary was rolled back on StateSaveErr!")
		}
		if _, err := os.Lstat(stagedArc); !os.IsNotExist(err) {
			t.Fatalf("distinct-basename stagedArchivePath %s was NOT removed inside locks!", stagedArc)
		}
		if _, err := os.Lstat(stagedBin); !os.IsNotExist(err) {
			t.Fatalf("distinct-basename stagedBinPath %s was NOT removed inside locks!", stagedBin)
		}
		// Verify new 16-hex publishGenId generated != old G1!
		rawMeta, _ := os.ReadFile(filepath.Join(dd, "bin", ".agent-hud-managed.json"))
		var meta paths.ManagedBinaryMetadata
		_ = json.Unmarshal(rawMeta, &meta)
		if len(meta.PublishGenID) != 16 || meta.PublishGenID == "1111111111111111" || meta.SHA256 != sha(newBody) {
			t.Fatalf("unexpected committed provenance: %+v", meta)
		}
	})

	// 5. Windows rename-aside commit + rollback on move-in failure.
	t.Run("windows_rename_aside_commit_and_rollback", func(t *testing.T) {
		tmp := t.TempDir()
		dd := filepath.Join(tmp, "data")
		cd := filepath.Join(tmp, "cache")
		binDir := filepath.Join(dd, "bin")
		_ = os.MkdirAll(binDir, 0o700)
		stageDir := filepath.Join(cd, "agent-hud", "update-stage")
		_ = os.MkdirAll(stageDir, 0o700)
		env := map[string]string{"HOME": tmp, "AGENT_HUD_DATA_DIR": dd, "XDG_CACHE_HOME": cd}

		oldBody := []byte("win-old-2.0.2")
		newBody := []byte("win-new-2.0.3")
		bp := filepath.Join(binDir, "agent-hud.exe")
		_ = os.WriteFile(bp, oldBody, 0o755)
		mb, _ := json.Marshal(paths.ManagedBinaryMetadata{
			SchemaVersion: 1, BinaryName: "agent-hud.exe", SHA256: sha(oldBody), InstalledAtUnix: 1700000000, PublishGenID: "1111111111111111",
		})
		_ = os.WriteFile(filepath.Join(binDir, ".agent-hud-managed.json"), mb, 0o600)

		stagedExe := filepath.Join(stageDir, fmt.Sprintf(".stage-%d-1700000000-cccccccc.exe", os.Getpid()))
		_ = os.WriteFile(stagedExe, newBody, 0o700)

		// Inject failure on 2nd rename (tmp -> target) -> automatic rollback preserves oldBody!
		var renCount atomic.Int32
		failMgr := paths.NewBinaryManager(
			paths.WithGOOS("windows"),
			paths.WithVersionProbeFn(func(context.Context, string) (string, error) { return "agent-hud 2.0.2", nil }),
			paths.WithRenameFn(func(o, n string) error {
				if renCount.Add(1) == 2 {
					return errors.New("injected move-in failure")
				}
				return os.Rename(o, n)
			}),
		)
		if res, err := failMgr.CommitStagedBinary(ctx, port.BinaryCommitRequest{
			AttemptID:         "win-fail",
			StagedPath:        stagedExe,
			ExpectedSHA256:    sha(newBody),
			TargetVersion:     "2.0.3",
			Env:               env,
			AcquireUpdateLock: func() (func(), bool, error) { return func() {}, true, nil },
			VerifyAttempt:     func() (bool, error) { return true, nil },
		}); err == nil || res.Action != "failed" {
			t.Fatalf("expected rollback failure, got (%+v, %v)", res, err)
		}
		if got, _ := os.ReadFile(bp); string(got) != string(oldBody) {
			t.Fatalf("Windows rollback did not restore old binary: got %q", string(got))
		}
	})

	_ = strings.TrimSpace
	_ = time.Now()
}

func TestCommitStagedBinary_RejectsSymlinkManagedMetadataBeforeVersionProbe(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX symlink test")
	}
	tmp := t.TempDir()
	dd := filepath.Join(tmp, "data")
	cd := filepath.Join(tmp, "cache")
	binDir := filepath.Join(dd, "bin")
	stageDir := filepath.Join(cd, "update-stage")
	_ = os.MkdirAll(binDir, 0o700)
	_ = os.MkdirAll(stageDir, 0o700)

	oldBin := []byte("#!/bin/sh\necho 'agent-hud 2.0.2'\n")
	oldSum := sha256.Sum256(oldBin)
	oldSHA := hex.EncodeToString(oldSum[:])
	bp := filepath.Join(binDir, "agent-hud")
	_ = os.WriteFile(bp, oldBin, 0o755)

	// Place valid metadata outside binDir and symlink .agent-hud-managed.json to it!
	outsideMeta := filepath.Join(tmp, "outside-meta.json")
	mb, _ := json.Marshal(paths.ManagedBinaryMetadata{
		SchemaVersion: 1, BinaryName: "agent-hud", SHA256: oldSHA, InstalledAtUnix: 1700000000, PublishGenID: "1111111111111111",
	})
	_ = os.WriteFile(outsideMeta, mb, 0o600)
	if err := os.Symlink(outsideMeta, filepath.Join(binDir, ".agent-hud-managed.json")); err != nil {
		t.Fatal(err)
	}

	newBin := []byte("#!/bin/sh\necho 'agent-hud 2.0.3'\n")
	newSum := sha256.Sum256(newBin)
	newSHA := hex.EncodeToString(newSum[:])
	stagedPath := filepath.Join(stageDir, fmt.Sprintf(".stage-%d-1700000000-aabbccdd.bin", os.Getpid()))
	_ = os.WriteFile(stagedPath, newBin, 0o700)

	var probeCalls atomic.Int32
	bm := paths.NewBinaryManager(
		paths.WithBinaryPathConfigurator(paths.NewPathManager(
			paths.WithWinEnvPathStore(paths.NewMemoryWinEnvPathStore("", paths.WinRegExpandSZ)),
			paths.WithDisallowRealWindowsRegistry(),
		)),
		paths.WithVersionProbeFn(func(context.Context, string) (string, error) {
			probeCalls.Add(1)
			return "2.0.2", nil
		}),
	)
	env := map[string]string{"HOME": tmp, "AGENT_HUD_DATA_DIR": dd, "XDG_CACHE_HOME": cd}
	res, err := bm.CommitStagedBinary(context.Background(), port.BinaryCommitRequest{
		AttemptID:      "att-symlink-meta",
		StagedPath:     stagedPath,
		ExpectedSHA256: newSHA,
		TargetVersion:  "2.0.3",
		Env:            env,
		AcquireUpdateLock: func() (func(), bool, error) {
			return func() {}, true, nil
		},
		VerifyAttempt: func() (bool, error) { return true, nil },
	})
	if err == nil || res.Reason != "unmanaged_binary" {
		t.Fatalf("expected unmanaged_binary rejection for symlink .agent-hud-managed.json, got res=%+v err=%v", res, err)
	}
	if probeCalls.Load() != 0 {
		t.Fatalf("CommitStagedBinary executed --version probe (%d calls) despite symlink .agent-hud-managed.json!", probeCalls.Load())
	}
}
