package app

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/paths"
	"github.com/FlameMida/agent-hud/internal/port"
)

type t06HostStore struct {
	depsByHost  map[string]port.HostDependencySnapshot
	unwireFn    func(host string, opts port.HostUninstallOptions) (port.HostUninstallResult, error)
	finalizeFn  func(host string, lease port.DataExclusiveLease) error
	wirePresent map[string]bool
}

func (f *t06HostStore) InspectHostDependencies(host string) (port.HostDependencySnapshot, error) {
	if dep, ok := f.depsByHost[host]; ok {
		return dep, nil
	}
	return port.HostDependencySnapshot{
		Host:                   host,
		ProbeComplete:          true,
		PrimarySlotOwnership:   "none",
		BoundBinaryPaths:       []string{},
		ActiveArtifacts:        []string{},
		PendingRestoreDigests:  []string{},
		ObservedPackageDigests: []string{},
	}, nil
}

func (f *t06HostStore) InspectWireState(host string) (port.WireStateInfo, error) {
	return port.WireStateInfo{Present: f.wirePresent[host]}, nil
}

func (f *t06HostStore) UnwireForUninstall(host string, opts port.HostUninstallOptions) (port.HostUninstallResult, error) {
	if f.unwireFn != nil {
		return f.unwireFn(host, opts)
	}
	return port.HostUninstallResult{Host: host, Status: "done"}, nil
}

func (f *t06HostStore) FinalizeHostUninstall(host string, lease port.DataExclusiveLease) error {
	if f.finalizeFn != nil {
		return f.finalizeFn(host, lease)
	}
	return nil
}

func (f *t06HostStore) EnsureManagedSkillOnly(host string) (port.SkillSyncResult, error) {
	return port.SkillSyncResult{Host: host, Status: "skipped"}, nil
}

type t06DaemonCtrl struct {
	shutdownFn      func(ctx context.Context, reqID string, onBeforeIPC func(port.DaemonTargetInfo) error) (port.DaemonShutdownResult, error)
	removeReceiptFn func(reqID string) error
	inspectFn       func(reqID, instID string) (port.DaemonShutdownReceipt, bool, error)
	pidDead         bool
}

func (f *t06DaemonCtrl) Shutdown(ctx context.Context, reqID string, onBeforeIPC func(port.DaemonTargetInfo) error) (port.DaemonShutdownResult, error) {
	if f.shutdownFn != nil {
		return f.shutdownFn(ctx, reqID, onBeforeIPC)
	}
	return port.DaemonShutdownResult{Action: "not_running", Message: "not running"}, nil
}

func (f *t06DaemonCtrl) ShutdownIfOutdated(context.Context, string) (port.DaemonShutdownResult, error) {
	return port.DaemonShutdownResult{Action: "not_running"}, nil
}

func (f *t06DaemonCtrl) InspectLastShutdownReceipt(reqID, instID string) (port.DaemonShutdownReceipt, bool, error) {
	if f.inspectFn != nil {
		return f.inspectFn(reqID, instID)
	}
	return port.DaemonShutdownReceipt{}, false, nil
}

func (f *t06DaemonCtrl) RemoveShutdownReceipt(reqID string) error {
	if f.removeReceiptFn != nil {
		return f.removeReceiptFn(reqID)
	}
	return nil
}

func (f *t06DaemonCtrl) IsPIDDead(int) bool { return f.pidDead }

type t06CleanerWrapper struct {
	*paths.UninstallCleaner
	acquirePurgeErr error
	purgeFn         func(target string, opts port.PurgeOptions) port.PurgeStepResult
	removeJournalFn func() error
}

func (w *t06CleanerWrapper) AcquirePurgeDomainLocks(needBin, needCache, needCfg bool) (func(), error) {
	if w.acquirePurgeErr != nil {
		return nil, w.acquirePurgeErr
	}
	return w.UninstallCleaner.AcquirePurgeDomainLocks(needBin, needCache, needCfg)
}

func (w *t06CleanerWrapper) PurgeTarget(target string, opts port.PurgeOptions) port.PurgeStepResult {
	if w.purgeFn != nil {
		return w.purgeFn(target, opts)
	}
	return w.UninstallCleaner.PurgeTarget(target, opts)
}

func (w *t06CleanerWrapper) RemoveJournal() error {
	if w.removeJournalFn != nil {
		return w.removeJournalFn()
	}
	return w.UninstallCleaner.RemoveJournal()
}

func newT06Env(t *testing.T) map[string]string {
	t.Helper()
	tmp := t.TempDir()
	if realTmp, err := filepath.EvalSymlinks(tmp); err == nil {
		tmp = realTmp
	}
	env := map[string]string{
		"HOME":            tmp,
		"XDG_CONFIG_HOME": filepath.Join(tmp, "cfg"),
		"XDG_CACHE_HOME":  filepath.Join(tmp, "cache"),
		"XDG_DATA_HOME":   filepath.Join(tmp, "data"),
	}
	for _, d := range []string{paths.ConfigDir(env), paths.CacheDir(env), paths.DataDir(env)} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	return env
}

func stepByID(steps []port.UninstallStepResult, id string) (port.UninstallStepResult, bool) {
	for _, st := range steps {
		if st.ID == id {
			return st, true
		}
	}
	return port.UninstallStepResult{}, false
}

func TestUninstallJournalValidationPositiveThreeResumeAndNegativeMatrix(t *testing.T) {
	ctx := context.Background()

	// Positive 3-resume #1: in_progress+BinaryDeleteAttempted -> failed -> domain lock contention (blocked_by_prior_failure) -> resume #3 succeeds!
	t.Run("three_resume_binary_delete_attempted_through_blocked_to_success", func(t *testing.T) {
		env := newT06Env(t)
		baseCleaner := paths.NewUninstallCleaner(env)
		cw := &t06CleanerWrapper{UninstallCleaner: baseCleaner}
		hs := &t06HostStore{}
		dc := &t06DaemonCtrl{}

		attempt := 0
		cw.purgeFn = func(target string, opts port.PurgeOptions) port.PurgeStepResult {
			if target != "binary" {
				return port.PurgeStepResult{Target: target, Status: "done"}
			}
			attempt++
			if attempt == 1 {
				if err := opts.CheckpointBinaryDeleteAttempted(); err != nil {
					t.Fatalf("CheckpointBinaryDeleteAttempted: %v", err)
				}
				return port.PurgeStepResult{Target: "binary", Status: "failed", Message: "transient binary err"}
			}
			// Resume #3 MUST receive BinaryDeleteAttempted=true preserved across blocked_by_prior_failure!
			if !opts.BinaryDeleteAttempted {
				t.Fatalf("expected BinaryDeleteAttempted=true preserved across blocked_by_prior_failure")
			}
			if err := opts.CheckpointBinaryRemoved(opts.FrozenTargets.StableBinaryPath); err != nil {
				t.Fatalf("CheckpointBinaryRemoved: %v", err)
			}
			return port.PurgeStepResult{Target: "binary", Status: "done", RemovedPaths: []string{opts.FrozenTargets.StableBinaryPath}}
		}

		svc := NewUninstallService("1.0.0", hs, dc, cw, nil)
		// Run 1: fails in purge.binary after checkpointing BinaryDeleteAttempted=true.
		rep1, code1, _ := svc.Apply(ctx, port.UninstallRequest{
			Hosts: []string{"claude"}, HostsExplicit: true, PurgeBinary: true, ConfirmPurge: true, Env: env,
		})
		if code1 == 0 || rep1.OK {
			t.Fatalf("Run 1 expected failure, got code=%d rep=%+v", code1, rep1)
		}

		// Run 2 (--resume): domain lock contention marks purge.binary blocked_by_prior_failure while keeping BinaryDeleteAttempted=true!
		cw.acquirePurgeErr = port.ErrUninstallInProgress
		rep2, code2, _ := svc.Apply(ctx, port.UninstallRequest{
			Resume: true, ConfirmPurge: true, Env: env,
		})
		if code2 == 0 || rep2.OK || rep2.ErrorCode != "uninstall_in_progress" {
			t.Fatalf("Run 2 expected uninstall_in_progress, got code=%d rep=%+v", code2, rep2)
		}
		jAfter2, ok, err := baseCleaner.LoadJournal()
		if err != nil || !ok {
			t.Fatalf("LoadJournal after blocked_by_prior_failure failed: ok=%v err=%v", ok, err)
		}
		binStep := jAfter2.Steps[len(jAfter2.Steps)-1]
		if binStep.Status != "blocked_by_prior_failure" || !binStep.BinaryDeleteAttempted {
			t.Fatalf("expected blocked_by_prior_failure with BinaryDeleteAttempted=true, got %+v", binStep)
		}

		// Plan MUST accept this journal cleanly (OK=true).
		plan, pErr := svc.Plan(ctx, port.UninstallRequest{Resume: true, Env: env})
		if pErr != nil || !plan.OK {
			t.Fatalf("Plan after blocked_by_prior_failure expected OK=true, got err=%v plan=%+v", pErr, plan)
		}

		// Run 3 (--resume): domain lock cleared -> succeeds!
		cw.acquirePurgeErr = nil
		rep3, code3, err3 := svc.Apply(ctx, port.UninstallRequest{
			Resume: true, ConfirmPurge: true, Env: env,
		})
		if err3 != nil || code3 != 0 || !rep3.OK {
			t.Fatalf("Run 3 expected success, got code=%d err=%v rep=%+v", code3, err3, rep3)
		}
	})

	// Positive 3-resume #2: in_progress+BinaryRemoved=true -> resume skipped -> finalize_failed -> resume success!
	t.Run("three_resume_binary_removed_skipped_finalize_failed_to_success", func(t *testing.T) {
		env := newT06Env(t)
		baseCleaner := paths.NewUninstallCleaner(env)
		cw := &t06CleanerWrapper{UninstallCleaner: baseCleaner}
		failFinalize := true
		hs := &t06HostStore{
			finalizeFn: func(host string, lease port.DataExclusiveLease) error {
				if host == "pi" && failFinalize {
					return errors.New("injected finalize err")
				}
				return nil
			},
		}
		dc := &t06DaemonCtrl{}

		targets := baseCleaner.ResolveBaseTargets()
		req := port.UninstallJournalRequest{
			Hosts:           []string{"pi"},
			PurgeBinary:     true,
			ResolvedTargets: targets,
		}
		steps := port.BuildInitialUninstallJournalSteps(req, true)
		steps[0].Status = "done"
		steps[1].Status = "skipped"
		steps[2].Status = "in_progress"
		steps[2].BinaryDeleteAttempted = true
		steps[2].BinaryRemoved = true
		if err := baseCleaner.SaveJournal(port.UninstallJournal{
			SchemaVersion: 1,
			RunID:         "run-bin-removed-resume",
			StartedAtUnix: 1700000000,
			UpdatedAtUnix: 1700000001,
			Request:       req,
			Steps:         steps,
		}); err != nil {
			t.Fatal(err)
		}

		cw.purgeFn = func(target string, opts port.PurgeOptions) port.PurgeStepResult {
			if target == "binary" {
				if !opts.BinaryDeleteAttempted || !opts.BinaryRemoved {
					t.Fatalf("expected BinaryDeleteAttempted & BinaryRemoved preserved")
				}
				return port.PurgeStepResult{Target: "binary", Status: "skipped", Message: "already removed"}
			}
			return port.PurgeStepResult{Target: target, Status: "skipped"}
		}

		svc := NewUninstallService("1.0.0", hs, dc, cw, nil)
		// Resume #1: purge.binary returns skipped (keeping BinaryRemoved=true), then finalize fails preserving journal!
		rep1, code1, _ := svc.Apply(ctx, port.UninstallRequest{Resume: true, ConfirmPurge: true, Env: env})
		if code1 == 0 || rep1.OK || rep1.ErrorCode != "finalize_failed" {
			t.Fatalf("Resume #1 expected finalize_failed, got code=%d rep=%+v", code1, rep1)
		}
		jMid, ok, err := baseCleaner.LoadJournal()
		if err != nil || !ok {
			t.Fatalf("journal must be preserved after finalize_failed and remain valid: ok=%v err=%v", ok, err)
		}
		if jMid.Steps[2].Status != "skipped" || !jMid.Steps[2].BinaryRemoved {
			t.Fatalf("purge.binary should keep skipped + BinaryRemoved=true: %+v", jMid.Steps[2])
		}

		// Resume #2: finalize cleared -> succeeds!
		failFinalize = false
		rep2, code2, err2 := svc.Apply(ctx, port.UninstallRequest{Resume: true, ConfirmPurge: true, Env: env})
		if err2 != nil || code2 != 0 || !rep2.OK {
			t.Fatalf("Resume #2 expected success, got code=%d err=%v rep=%+v", code2, err2, rep2)
		}
	})

	// Negative matrix on disk: Plan (OK=false, err==nil) and Apply(Resume=true) (non-0) BOTH reject & preserve disk verbatim.
	t.Run("negative_disk_matrix_plan_and_apply_consistent", func(t *testing.T) {
		const validReqID = "0123456789abcdef0123456789abcdef"
		cases := []struct {
			name string
			make func(targets port.UninstallJournalTargets) []byte
		}{
			{
				name: "oversized_over_1mib",
				make: func(targets port.UninstallJournalTargets) []byte {
					req := port.UninstallJournalRequest{Hosts: []string{"claude"}, ResolvedTargets: targets}
					j := port.UninstallJournal{
						SchemaVersion: 1, RunID: "big-disk", Request: req,
						Steps: port.BuildInitialUninstallJournalSteps(req, true),
					}
					b, _ := json.Marshal(j)
					return append(b, []byte(strings.Repeat(" ", int(paths.MaxStateFileBytes)+2048))...)
				},
			},
			{
				name: "empty_steps",
				make: func(targets port.UninstallJournalTargets) []byte {
					j := port.UninstallJournal{
						SchemaVersion: 1, RunID: "empty",
						Request: port.UninstallJournalRequest{Hosts: []string{"claude"}, ResolvedTargets: targets},
						Steps:   []port.UninstallJournalStep{},
					}
					b, _ := json.Marshal(j)
					return b
				},
			},
			{
				name: "reordered_phase_b",
				make: func(targets port.UninstallJournalTargets) []byte {
					req := port.UninstallJournalRequest{Hosts: []string{"claude"}, PurgeAll: true, ResolvedTargets: targets}
					steps := port.BuildInitialUninstallJournalSteps(req, true)
					steps[2], steps[6] = steps[6], steps[2]
					j := port.UninstallJournal{SchemaVersion: 1, RunID: "reord", Request: req, Steps: steps}
					b, _ := json.Marshal(j)
					return b
				},
			},
			{
				name: "missing_daemon_shutdown_when_daemonCtrl_present",
				make: func(targets port.UninstallJournalTargets) []byte {
					req := port.UninstallJournalRequest{Hosts: []string{"claude"}, ResolvedTargets: targets}
					j := port.UninstallJournal{
						SchemaVersion: 1, RunID: "nod", Request: req,
						Steps: port.BuildInitialUninstallJournalSteps(req, false),
					}
					b, _ := json.Marshal(j)
					return b
				},
			},
			{
				name: "renamed_daemon_shutdown",
				make: func(targets port.UninstallJournalTargets) []byte {
					req := port.UninstallJournalRequest{Hosts: []string{"claude"}, ResolvedTargets: targets}
					steps := port.BuildInitialUninstallJournalSteps(req, true)
					steps[1].ID = "daemon.halt"
					j := port.UninstallJournal{SchemaVersion: 1, RunID: "ren", Request: req, Steps: steps}
					b, _ := json.Marshal(j)
					return b
				},
			},
			{
				name: "non_binary_step_with_binary_checkpoint",
				make: func(targets port.UninstallJournalTargets) []byte {
					req := port.UninstallJournalRequest{Hosts: []string{"claude"}, PurgeCache: true, ResolvedTargets: targets}
					steps := port.BuildInitialUninstallJournalSteps(req, true)
					steps[2].Status = "done"
					steps[2].BinaryDeleteAttempted = true
					j := port.UninstallJournal{SchemaVersion: 1, RunID: "nonbin", Request: req, Steps: steps}
					b, _ := json.Marshal(j)
					return b
				},
			},
			{
				name: "binary_removed_without_attempted",
				make: func(targets port.UninstallJournalTargets) []byte {
					req := port.UninstallJournalRequest{Hosts: []string{"claude"}, PurgeBinary: true, ResolvedTargets: targets}
					steps := port.BuildInitialUninstallJournalSteps(req, true)
					steps[2].Status = "done"
					steps[2].BinaryRemoved = true
					j := port.UninstallJournal{SchemaVersion: 1, RunID: "bininv", Request: req, Steps: steps}
					b, _ := json.Marshal(j)
					return b
				},
			},
			{
				name: "half_baked_latch_triple",
				make: func(targets port.UninstallJournalTargets) []byte {
					req := port.UninstallJournalRequest{Hosts: []string{"claude"}, ResolvedTargets: targets}
					steps := port.BuildInitialUninstallJournalSteps(req, true)
					steps[1].Status = "in_progress"
					steps[1].ShutdownRequestID = validReqID
					steps[1].DaemonInstanceID = "inst-A"
					steps[1].DaemonInstancePID = 0
					steps[1].UnresolvedFlushFailure = true
					j := port.UninstallJournal{SchemaVersion: 1, RunID: "half", Request: req, Steps: steps}
					b, _ := json.Marshal(j)
					return b
				},
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				env := newT06Env(t)
				baseCleaner := paths.NewUninstallCleaner(env)
				targets := baseCleaner.ResolveBaseTargets()
				jPath := filepath.Join(paths.DataDir(env), "uninstall-journal.json")
				raw := tc.make(targets)
				if err := os.WriteFile(jPath, raw, 0o600); err != nil {
					t.Fatal(err)
				}

				svc := NewUninstallService("1.0.0", &t06HostStore{}, &t06DaemonCtrl{}, baseCleaner, nil)
				plan, pErr := svc.Plan(ctx, port.UninstallRequest{Resume: true, Env: env})
				if pErr != nil {
					t.Fatalf("Plan(%s) expected err==nil with OK=false, got err=%v", tc.name, pErr)
				}
				if plan.OK || len(plan.BlockingReasons) == 0 {
					t.Fatalf("Plan(%s) expected OK=false + BlockingReasons, got %+v", tc.name, plan)
				}

				rep, code, aErr := svc.Apply(ctx, port.UninstallRequest{Resume: true, ConfirmPurge: true, Env: env})
				if code == 0 || aErr == nil || rep.OK {
					t.Fatalf("Apply(%s) expected rejection, got code=%d err=%v rep=%+v", tc.name, code, aErr, rep)
				}
				// Journal on disk MUST remain verbatim!
				after, _ := os.ReadFile(jPath)
				if string(after) != string(raw) {
					t.Fatalf("case %s mutated invalid journal on disk", tc.name)
				}
			})
		}
	})

	// Oversized SaveJournal fails with ErrFileTooLarge, preserves previous valid journal bytes,
	// and Plan + Apply(Resume: true) still succeed using that preserved valid journal.
	t.Run("oversized_save_journal_preserves_valid_journal_for_plan_and_resume", func(t *testing.T) {
		env := newT06Env(t)
		baseCleaner := paths.NewUninstallCleaner(env)
		targets := baseCleaner.ResolveBaseTargets()
		req := port.UninstallJournalRequest{Hosts: []string{"claude"}, ResolvedTargets: targets}
		validJ := port.UninstallJournal{
			SchemaVersion: 1,
			RunID:         "run-preserved-valid",
			StartedAtUnix: 1700000000,
			UpdatedAtUnix: 1700000001,
			Request:       req,
			Steps:         port.BuildInitialUninstallJournalSteps(req, true),
		}
		if err := baseCleaner.SaveJournal(validJ); err != nil {
			t.Fatalf("SaveJournal(valid): %v", err)
		}
		jPath := filepath.Join(paths.DataDir(env), "uninstall-journal.json")
		origBytes, err := os.ReadFile(jPath)
		if err != nil {
			t.Fatal(err)
		}

		bigJ := validJ
		bigJ.Steps = append([]port.UninstallJournalStep(nil), validJ.Steps...)
		bigJ.Steps[0].Message = strings.Repeat("Z", int(paths.MaxStateFileBytes)+4096)
		if sErr := baseCleaner.SaveJournal(bigJ); !errors.Is(sErr, paths.ErrFileTooLarge) {
			t.Fatalf("SaveJournal(big) err = %v, want ErrFileTooLarge", sErr)
		}
		if after, _ := os.ReadFile(jPath); string(after) != string(origBytes) {
			t.Fatalf("oversized SaveJournal altered previous valid journal bytes")
		}

		svc := NewUninstallService("1.0.0", &t06HostStore{}, &t06DaemonCtrl{}, baseCleaner, nil)
		plan, pErr := svc.Plan(ctx, port.UninstallRequest{Resume: true, Env: env})
		if pErr != nil || !plan.OK || plan.JournalSummary == nil || plan.JournalSummary.RunID != "run-preserved-valid" {
			t.Fatalf("Plan on preserved valid journal failed: err=%v plan=%+v", pErr, plan)
		}
		rep, code, aErr := svc.Apply(ctx, port.UninstallRequest{Resume: true, Env: env})
		if aErr != nil || code != 0 || !rep.OK {
			t.Fatalf("Apply(Resume: true) on preserved valid journal failed: code=%d err=%v rep=%+v", code, aErr, rep)
		}
	})
}

func TestUninstallPreservedPathsReconciledAcrossSuccessNoPurgeFailureAndResume(t *testing.T) {
	ctx := context.Background()

	// Case 1: Phase B protects pi-wire.json & shutdown receipt -> Finalize deletes both -> BOTH dropped from PreservedPaths!
	t.Run("finalize_success_removes_pi_backup_and_receipt_from_preserved", func(t *testing.T) {
		env := newT06Env(t)
		baseCleaner := paths.NewUninstallCleaner(env)
		piBk := filepath.Join(paths.DataDir(env), "backups", "pi-wire.json")
		if err := os.MkdirAll(filepath.Dir(piBk), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(piBk, []byte(`{"source":"local"}`), 0o600); err != nil {
			t.Fatal(err)
		}

		var createdReceipt string
		dc := &t06DaemonCtrl{
			shutdownFn: func(_ context.Context, reqID string, onBeforeIPC func(port.DaemonTargetInfo) error) (port.DaemonShutdownResult, error) {
				if err := onBeforeIPC(port.DaemonTargetInfo{InstanceID: "inst-1", PID: 9999}); err != nil {
					return port.DaemonShutdownResult{}, err
				}
				createdReceipt = filepath.Join(paths.CacheDir(env), "daemon-shutdown-receipt-"+reqID+".json")
				if err := os.WriteFile(createdReceipt, []byte(`{"ok":true}`), 0o600); err != nil {
					return port.DaemonShutdownResult{}, err
				}
				return port.DaemonShutdownResult{Action: "shutdown"}, nil
			},
			removeReceiptFn: func(reqID string) error {
				return os.Remove(filepath.Join(paths.CacheDir(env), "daemon-shutdown-receipt-"+reqID+".json"))
			},
		}
		hs := &t06HostStore{
			finalizeFn: func(host string, _ port.DataExclusiveLease) error {
				if host == "pi" {
					return os.Remove(piBk)
				}
				return nil
			},
		}

		svc := NewUninstallService("1.0.0", hs, dc, baseCleaner, nil)
		rep, code, err := svc.Apply(ctx, port.UninstallRequest{
			Hosts: []string{"pi"}, HostsExplicit: true, PurgeAll: true, ConfirmPurge: true, Env: env,
		})
		if err != nil || code != 0 || !rep.OK {
			t.Fatalf("Apply failed: code=%d err=%v rep=%+v", code, err, rep)
		}
		if dr, ok := stepByID(rep.Steps, "purge.data_residuals"); !ok || slices.Contains(dr.PreservedPaths, piBk) {
			t.Fatalf("pi-wire.json should be dropped from purge.data_residuals.PreservedPaths: %+v", dr)
		}
		if pc, ok := stepByID(rep.Steps, "purge.cache"); !ok || slices.Contains(pc.PreservedPaths, createdReceipt) {
			t.Fatalf("receipt should be dropped from purge.cache.PreservedPaths: %+v", pc)
		}
	})

	// Case 2: No-purge AND partial --purge-config (no purge.data_residuals / purge.cache) -> Finalize failure attributes to host.pi & daemon.shutdown, sets finalize_failed, preserves journal!
	for _, withConfigPurge := range []bool{false, true} {
		name := "no_purge_finalize_failure_attributes_to_host_pi_and_daemon_shutdown"
		if withConfigPurge {
			name = "purge_config_only_finalize_failure_attributes_to_host_pi_and_daemon_shutdown"
		}
		t.Run(name, func(t *testing.T) {
			env := newT06Env(t)
			baseCleaner := paths.NewUninstallCleaner(env)
			piBk := filepath.Join(paths.DataDir(env), "backups", "pi-wire.json")
			if err := os.MkdirAll(filepath.Dir(piBk), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(piBk, []byte(`{"source":"local"}`), 0o600); err != nil {
				t.Fatal(err)
			}

			var createdReceipt string
			failPiFinalize := true
			failReceiptRm := true
			dc := &t06DaemonCtrl{
				shutdownFn: func(_ context.Context, reqID string, onBeforeIPC func(port.DaemonTargetInfo) error) (port.DaemonShutdownResult, error) {
					if err := onBeforeIPC(port.DaemonTargetInfo{InstanceID: "inst-2", PID: 8888}); err != nil {
						return port.DaemonShutdownResult{}, err
					}
					createdReceipt = filepath.Join(paths.CacheDir(env), "daemon-shutdown-receipt-"+reqID+".json")
					if err := os.WriteFile(createdReceipt, []byte(`{"ok":true}`), 0o600); err != nil {
						return port.DaemonShutdownResult{}, err
					}
					return port.DaemonShutdownResult{Action: "shutdown"}, nil
				},
				removeReceiptFn: func(reqID string) error {
					if failReceiptRm {
						return errors.New("injected receipt remove failure")
					}
					return os.Remove(filepath.Join(paths.CacheDir(env), "daemon-shutdown-receipt-"+reqID+".json"))
				},
			}
			hs := &t06HostStore{
				finalizeFn: func(host string, _ port.DataExclusiveLease) error {
					if host == "pi" {
						if failPiFinalize {
							return errors.New("injected pi finalize failure")
						}
						return os.Remove(piBk)
					}
					return nil
				},
			}

			svc := NewUninstallService("1.0.0", hs, dc, baseCleaner, nil)
			rep, code, err := svc.Apply(ctx, port.UninstallRequest{
				Hosts:         []string{"pi"},
				HostsExplicit: true,
				PurgeConfig:   withConfigPurge,
				ConfirmPurge:  withConfigPurge,
				Env:           env,
			})
			if err == nil || code == 0 || rep.OK || rep.ErrorCode != "finalize_failed" {
				t.Fatalf("expected finalize_failed, got code=%d err=%v rep=%+v", code, err, rep)
			}
			// Journal MUST remain on disk for --resume!
			if _, ok, jErr := baseCleaner.LoadJournal(); jErr != nil || !ok {
				t.Fatalf("journal must be preserved after finalize_failed: ok=%v err=%v", ok, jErr)
			}
			hostPi, okPi := stepByID(rep.Steps, "host.pi")
			if !okPi || !slices.Contains(hostPi.PreservedPaths, piBk) {
				t.Fatalf("expected %s attributed to host.pi.PreservedPaths, got %+v", piBk, hostPi)
			}
			daemonSt, okD := stepByID(rep.Steps, "daemon.shutdown")
			if !okD || !slices.Contains(daemonSt.PreservedPaths, createdReceipt) {
				t.Fatalf("expected %s attributed to daemon.shutdown.PreservedPaths, got %+v", createdReceipt, daemonSt)
			}

			// Clear failures and --resume -> succeeds, cleans both paths, clears PreservedPaths, removes journal.
			failPiFinalize = false
			failReceiptRm = false
			dc.shutdownFn = nil // daemon already stopped
			rep2, code2, err2 := svc.Apply(ctx, port.UninstallRequest{
				Resume: true, ConfirmPurge: withConfigPurge, Env: env,
			})
			if err2 != nil || code2 != 0 || !rep2.OK {
				t.Fatalf("resume after finalize_failed expected success, got code=%d err=%v rep=%+v", code2, err2, rep2)
			}
			hostPi2, _ := stepByID(rep2.Steps, "host.pi")
			daemonSt2, _ := stepByID(rep2.Steps, "daemon.shutdown")
			if len(hostPi2.PreservedPaths) != 0 || len(daemonSt2.PreservedPaths) != 0 {
				t.Fatalf("expected empty PreservedPaths after resume finalize success, got host.pi=%+v daemon=%+v", hostPi2.PreservedPaths, daemonSt2.PreservedPaths)
			}
		})
	}

	// Case 3: --purge all secondary data_residuals success (merges AffectedPaths & ManualFollowups) and failure (finalize_failed + preserves journal & paths).
	t.Run("secondary_data_residuals_merges_affected_and_followups_and_handles_failure", func(t *testing.T) {
		// 3a: Secondary success merges RemovedPaths into purge.data_residuals.AffectedPaths and ManualFollowups into top-level ManualFollowups.
		env := newT06Env(t)
		baseCleaner := paths.NewUninstallCleaner(env)
		extraCleaned := filepath.Join(paths.DataDir(env), "backups", "extra-residual.tmp")
		var drCalls int
		cw := &t06CleanerWrapper{
			UninstallCleaner: baseCleaner,
			purgeFn: func(target string, opts port.PurgeOptions) port.PurgeStepResult {
				if target == "data_residuals" {
					drCalls++
					if drCalls == 2 {
						return port.PurgeStepResult{
							Target:          "data_residuals",
							Status:          "done",
							RemovedPaths:    []string{extraCleaned},
							ManualFollowups: []string{"manual followup from secondary data_residuals"},
						}
					}
				}
				return baseCleaner.PurgeTarget(target, opts)
			},
		}
		svc := NewUninstallService("1.0.0", &t06HostStore{}, &t06DaemonCtrl{}, cw, nil)
		rep, code, err := svc.Apply(ctx, port.UninstallRequest{
			Hosts: []string{"pi"}, HostsExplicit: true, PurgeAll: true, ConfirmPurge: true, Env: env,
		})
		if err != nil || code != 0 || !rep.OK {
			t.Fatalf("3a expected success, got code=%d err=%v rep=%+v", code, err, rep)
		}
		dr, _ := stepByID(rep.Steps, "purge.data_residuals")
		if !slices.Contains(dr.AffectedPaths, extraCleaned) {
			t.Fatalf("secondary RemovedPaths not merged into purge.data_residuals.AffectedPaths: %+v", dr.AffectedPaths)
		}
		if !slices.Contains(rep.ManualFollowups, "manual followup from secondary data_residuals") {
			t.Fatalf("secondary ManualFollowups not merged into top-level ManualFollowups: %+v", rep.ManualFollowups)
		}

		// 3b: Secondary data_residuals fails -> OK=false, finalize_failed, undeleted path stays in PreservedPaths, journal preserved!
		env2 := newT06Env(t)
		baseCleaner2 := paths.NewUninstallCleaner(env2)
		stuckFile := filepath.Join(paths.DataDir(env2), "backups", "stuck-residual.json")
		if err := os.MkdirAll(filepath.Dir(stuckFile), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(stuckFile, []byte(`{}`), 0o600); err != nil {
			t.Fatal(err)
		}
		drCalls2 := 0
		cw2 := &t06CleanerWrapper{
			UninstallCleaner: baseCleaner2,
			purgeFn: func(target string, opts port.PurgeOptions) port.PurgeStepResult {
				if target == "data_residuals" {
					drCalls2++
					if drCalls2 == 2 {
						return port.PurgeStepResult{
							Target:         "data_residuals",
							Status:         "failed",
							Message:        "cannot remove backups dir",
							PreservedPaths: []string{stuckFile},
						}
					}
				}
				return baseCleaner2.PurgeTarget(target, opts)
			},
		}
		svc2 := NewUninstallService("1.0.0", &t06HostStore{}, &t06DaemonCtrl{}, cw2, nil)
		rep2, code2, _ := svc2.Apply(ctx, port.UninstallRequest{
			Hosts: []string{"pi"}, HostsExplicit: true, PurgeAll: true, ConfirmPurge: true, Env: env2,
		})
		if code2 == 0 || rep2.OK || rep2.ErrorCode != "finalize_failed" {
			t.Fatalf("3b expected finalize_failed, got code=%d rep=%+v", code2, rep2)
		}
		dr2, _ := stepByID(rep2.Steps, "purge.data_residuals")
		if !slices.Contains(dr2.PreservedPaths, stuckFile) {
			t.Fatalf("3b expected %s preserved in purge.data_residuals.PreservedPaths: %+v", stuckFile, dr2)
		}
		if _, ok, jErr := baseCleaner2.LoadJournal(); jErr != nil || !ok {
			t.Fatalf("3b journal must be preserved on secondary data_residuals failure: ok=%v err=%v", ok, jErr)
		}
	})

	// Case 4: Other host retains backup -> secondary data_residuals skipped -> other host backup preserved in PreservedPaths while pi-wire.json dropped!
	t.Run("other_host_backup_skips_secondary_and_preserves_original_backup", func(t *testing.T) {
		env := newT06Env(t)
		baseCleaner := paths.NewUninstallCleaner(env)
		bkDir := filepath.Join(paths.DataDir(env), "backups")
		if err := os.MkdirAll(bkDir, 0o700); err != nil {
			t.Fatal(err)
		}
		codexBk := filepath.Join(bkDir, "codex-statusline.json")
		piBk := filepath.Join(bkDir, "pi-wire.json")
		if err := os.WriteFile(codexBk, []byte(`{"host":"codex"}`), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(piBk, []byte(`{"source":"local"}`), 0o600); err != nil {
			t.Fatal(err)
		}

		drCalls := 0
		cw := &t06CleanerWrapper{
			UninstallCleaner: baseCleaner,
			purgeFn: func(target string, opts port.PurgeOptions) port.PurgeStepResult {
				if target == "data_residuals" {
					drCalls++
				}
				return baseCleaner.PurgeTarget(target, opts)
			},
		}
		hs := &t06HostStore{
			depsByHost: map[string]port.HostDependencySnapshot{
				"codex": {Host: "codex", ProbeComplete: true, PrimarySlotOwnership: "foreign", BackupAvailable: true},
				"pi":    {Host: "pi", ProbeComplete: true, PrimarySlotOwnership: "none", BackupAvailable: true},
			},
			unwireFn: func(host string, _ port.HostUninstallOptions) (port.HostUninstallResult, error) {
				if host == "codex" {
					return port.HostUninstallResult{Host: "codex", Status: "partial_foreign_preserved", RemainingBackups: []string{codexBk}}, nil
				}
				return port.HostUninstallResult{Host: host, Status: "done"}, nil
			},
			finalizeFn: func(host string, _ port.DataExclusiveLease) error {
				if host == "pi" {
					return os.Remove(piBk)
				}
				return nil
			},
		}
		svc := NewUninstallService("1.0.0", hs, &t06DaemonCtrl{}, cw, nil)
		rep, code, err := svc.Apply(ctx, port.UninstallRequest{
			Hosts: []string{"claude", "agy", "pi", "codex"}, HostsExplicit: true, PurgeAll: true, ConfirmPurge: true, Env: env,
		})
		if err != nil || code != 0 || !rep.OK {
			t.Fatalf("Case 4 expected success, got code=%d err=%v rep=%+v", code, err, rep)
		}
		if drCalls != 1 {
			t.Fatalf("expected secondary data_residuals skipped when other host retains backup, got %d calls", drCalls)
		}
		dr, _ := stepByID(rep.Steps, "purge.data_residuals")
		if !slices.Contains(dr.PreservedPaths, codexBk) {
			t.Fatalf("codex backup must remain in purge.data_residuals.PreservedPaths: %+v", dr.PreservedPaths)
		}
		if slices.Contains(dr.PreservedPaths, piBk) {
			t.Fatalf("deleted pi-wire.json must be dropped from purge.data_residuals.PreservedPaths: %+v", dr.PreservedPaths)
		}
	})

	// Case 5: RemoveJournal fails after Phase B -> --resume skips completed Phase B steps, reconstructs tracked paths from trusted sources, reconciles PreservedPaths!
	t.Run("remove_journal_failure_then_resume_reconciles_stale_preserved_paths", func(t *testing.T) {
		env := newT06Env(t)
		baseCleaner := paths.NewUninstallCleaner(env)
		piBk := filepath.Join(paths.DataDir(env), "backups", "pi-wire.json")
		if err := os.MkdirAll(filepath.Dir(piBk), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(piBk, []byte(`{"source":"local"}`), 0o600); err != nil {
			t.Fatal(err)
		}

		var createdReceipt string
		dc := &t06DaemonCtrl{
			shutdownFn: func(_ context.Context, reqID string, onBeforeIPC func(port.DaemonTargetInfo) error) (port.DaemonShutdownResult, error) {
				if err := onBeforeIPC(port.DaemonTargetInfo{InstanceID: "inst-5", PID: 7777}); err != nil {
					return port.DaemonShutdownResult{}, err
				}
				createdReceipt = filepath.Join(paths.CacheDir(env), "daemon-shutdown-receipt-"+reqID+".json")
				if err := os.WriteFile(createdReceipt, []byte(`{"ok":true}`), 0o600); err != nil {
					return port.DaemonShutdownResult{}, err
				}
				return port.DaemonShutdownResult{Action: "shutdown"}, nil
			},
			removeReceiptFn: func(reqID string) error {
				err := os.Remove(filepath.Join(paths.CacheDir(env), "daemon-shutdown-receipt-"+reqID+".json"))
				if errors.Is(err, os.ErrNotExist) {
					return nil
				}
				return err
			},
		}
		hs := &t06HostStore{
			finalizeFn: func(host string, _ port.DataExclusiveLease) error {
				if host == "pi" {
					err := os.Remove(piBk)
					if errors.Is(err, os.ErrNotExist) {
						return nil
					}
					return err
				}
				return nil
			},
		}
		failRmJournal := true
		cw := &t06CleanerWrapper{
			UninstallCleaner: baseCleaner,
			removeJournalFn: func() error {
				if failRmJournal {
					return errors.New("injected RemoveJournal error")
				}
				return baseCleaner.RemoveJournal()
			},
		}

		svc := NewUninstallService("1.0.0", hs, dc, cw, nil)
		rep1, code1, _ := svc.Apply(ctx, port.UninstallRequest{
			Hosts: []string{"pi"}, HostsExplicit: true, PurgeAll: true, ConfirmPurge: true, Env: env,
		})
		if code1 == 0 || rep1.OK || rep1.ErrorCode != "journal_remove_failed" {
			t.Fatalf("Run 1 expected journal_remove_failed, got code=%d rep=%+v", code1, rep1)
		}

		// Resume: Phase B steps are already done (skipped), trusted tracked paths are reconstructed & reconciled!
		failRmJournal = false
		dc.shutdownFn = nil
		rep2, code2, err2 := svc.Apply(ctx, port.UninstallRequest{
			Resume: true, ConfirmPurge: true, Env: env,
		})
		if err2 != nil || code2 != 0 || !rep2.OK {
			t.Fatalf("Resume expected success, got code=%d err=%v rep=%+v", code2, err2, rep2)
		}
		if dr, _ := stepByID(rep2.Steps, "purge.data_residuals"); slices.Contains(dr.PreservedPaths, piBk) {
			t.Fatalf("resume must reconcile stale pi-wire.json out of purge.data_residuals.PreservedPaths: %+v", dr.PreservedPaths)
		}
		if pc, _ := stepByID(rep2.Steps, "purge.cache"); slices.Contains(pc.PreservedPaths, createdReceipt) {
			t.Fatalf("resume must reconcile stale receipt out of purge.cache.PreservedPaths: %+v", pc.PreservedPaths)
		}
	})

	// Direct unit check on reconcilePreservedPaths signature & fallback attribution.
	t.Run("direct_reconcilePreservedPaths_fallback_and_lstat", func(t *testing.T) {
		tmp := t.TempDir()
		existingPath := filepath.Join(tmp, "still-exists.json")
		missingPath := filepath.Join(tmp, "already-gone.json")
		if err := os.WriteFile(existingPath, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		steps := []port.UninstallJournalStep{
			{ID: "host.pi", Phase: "phase_a", Target: "pi", Status: "done"},
			{ID: "daemon.shutdown", Phase: "phase_a", Target: "daemon", Status: "done"},
		}
		reconciled, followups, errs := reconcilePreservedPaths(
			steps,
			map[string][]string{
				"purge.data_residuals": {existingPath, missingPath},
				"purge.cache":          {missingPath},
			},
			&port.PurgeStepResult{Status: "done", ManualFollowups: []string{"note-1"}},
			map[string]bool{},
		)
		if len(errs) != 0 || !slices.Contains(followups, "note-1") {
			t.Fatalf("unexpected reconcile results: followups=%v errs=%v", followups, errs)
		}
		if !slices.Contains(reconciled[0].PreservedPaths, existingPath) || slices.Contains(reconciled[0].PreservedPaths, missingPath) {
			t.Fatalf("expected existingPath kept & missingPath dropped on host.pi fallback: %+v", reconciled[0].PreservedPaths)
		}
	})
}
