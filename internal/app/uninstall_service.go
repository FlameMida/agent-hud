package app

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/FlameMida/agent-hud/internal/port"
)

var canonicalUninstallHosts = []string{"claude", "agy", "pi", "codex"}

// UninstallService implements read-only uninstall planning and recoverable two-phase,
// four-lock mutually exclusive uninstallation.
type UninstallService struct {
	version        string
	hostStore      port.UninstallHostStore
	daemonCtrl     port.DaemonShutdownController
	cleaner        port.UninstallFileCleaner
	binInspector   port.BinaryInspector
	beforeLockHook func()
}

var _ port.UninstallUseCase = (*UninstallService)(nil)

// NewUninstallService constructs an UninstallService wired to its outbound ports.
func NewUninstallService(
	version string,
	hostStore port.UninstallHostStore,
	daemonCtrl port.DaemonShutdownController,
	cleaner port.UninstallFileCleaner,
	binInspector port.BinaryInspector,
) *UninstallService {
	return &UninstallService{
		version:      version,
		hostStore:    hostStore,
		daemonCtrl:   daemonCtrl,
		cleaner:      cleaner,
		binInspector: binInspector,
	}
}

// SetBeforeLockHook installs an optional test hook invoked after unlocked pre-checks
// and immediately before acquiring the exclusive data lifecycle lock.
func (s *UninstallService) SetBeforeLockHook(fn func()) {
	s.beforeLockHook = fn
}

// Plan returns a strictly read-only, lock-free uninstall execution preview.
func (s *UninstallService) Plan(_ context.Context, req port.UninstallRequest) (port.UninstallPlan, error) {
	if s.hostStore == nil || s.cleaner == nil {
		return port.UninstallPlan{}, errors.New("uninstall service dependencies unavailable")
	}
	hosts, err := normalizeUninstallHosts(req.Hosts, req.HostsExplicit)
	if err != nil {
		return port.UninstallPlan{}, err
	}

	plan := port.UninstallPlan{
		BlockingReasons: []string{},
		Dependencies:    []port.HostDependencySnapshot{},
		Steps:           []port.UninstallStepPlan{},
		ManualFollowups: []string{},
	}

	journal, hasJournal, jErr := s.cleaner.LoadJournal()
	journalValid := false
	if jErr != nil {
		plan.BlockingReasons = append(plan.BlockingReasons, fmt.Sprintf("corrupt uninstall journal: %v", jErr))
	} else if hasJournal {
		plan.HasUnfinishedJournal = true
		jCopy := journal
		plan.JournalSummary = &jCopy
		if vErr := port.ValidateUninstallJournal(journal, s.daemonCtrl != nil); vErr != nil {
			plan.BlockingReasons = append(plan.BlockingReasons, fmt.Sprintf("invalid uninstall journal: %v", vErr))
		} else {
			journalValid = true
		}
	}

	eff := port.UninstallJournalRequest{
		Hosts:          hosts,
		PurgeCache:     req.PurgeCache,
		PurgeConfig:    req.PurgeConfig,
		PurgePiPackage: req.PurgePiPackage,
		PurgeBinary:    req.PurgeBinary,
		PurgeAll:       req.PurgeAll,
	}
	if journalValid && req.Resume {
		eff = journal.Request
	}
	plan.RequiresConfirmPurge = hasAnyPurge(eff) || (journalValid && hasAnyPurge(journal.Request))

	depsByHost, depList := s.inspectAllHosts()
	plan.Dependencies = depList

	inv := s.cleaner.InspectPurgeTargets(req.CWD)
	baseTargets := s.cleaner.ResolveBaseTargets()
	if strings.TrimSpace(baseTargets.SocketPathError) != "" {
		plan.BlockingReasons = append(plan.BlockingReasons, fmt.Sprintf("invalid_socket_path: %s", baseTargets.SocketPathError))
	}

	if !hasJournal || req.Resume {
		plan.BlockingReasons = append(plan.BlockingReasons, checkUnselectedDependencies(eff, depsByHost)...)
	}

	for _, h := range eff.Hosts {
		dep := depsByHost[h]
		sp := port.UninstallStepPlan{
			ID:              "host." + h,
			Phase:           "phase_a",
			Target:          h,
			Action:          "unwire",
			Reversible:      true,
			BackupAvailable: dep.BackupAvailable,
			AffectedPaths:   append([]string{}, dep.ActiveArtifacts...),
		}
		if dep.PrimarySlotOwnership == "foreign" {
			sp.ForeignWarning = fmt.Sprintf("%s primary slot is owned by another tool and will be preserved", h)
		}
		if !dep.ProbeComplete {
			sp.ManualNote = dep.ProbeError
		}
		plan.Steps = append(plan.Steps, sp)
	}
	if s.daemonCtrl != nil {
		var sockPaths []string
		if baseTargets.SocketPath != "" {
			sockPaths = []string{baseTargets.SocketPath}
		} else {
			sockPaths = []string{}
		}
		plan.Steps = append(plan.Steps, port.UninstallStepPlan{
			ID:            "daemon.shutdown",
			Phase:         "phase_a",
			Target:        "daemon",
			Action:        "shutdown",
			Reversible:    true,
			AffectedPaths: sockPaths,
		})
	}
	for _, pt := range plannedPurgeTargets(eff) {
		var affected []string
		switch pt {
		case "cache":
			if inv.CacheDir != "" {
				affected = []string{inv.CacheDir}
			}
		case "pi_package":
			if inv.PiPackageDir != "" {
				affected = []string{inv.PiPackageDir}
			}
		case "config":
			if inv.ConfigDir != "" {
				affected = []string{inv.ConfigDir}
			}
		case "data_residuals":
			if inv.DataDir != "" {
				affected = []string{filepath.Join(inv.DataDir, "wire-state"), filepath.Join(inv.DataDir, "backups")}
			}
		case "binary":
			if inv.StableBinaryPath != "" {
				affected = []string{inv.StableBinaryPath}
			}
		}
		if affected == nil {
			affected = []string{}
		}
		plan.Steps = append(plan.Steps, port.UninstallStepPlan{
			ID:            "purge." + pt,
			Phase:         "phase_b",
			Target:        pt,
			Action:        "purge",
			Reversible:    false,
			AffectedPaths: affected,
		})
	}

	plan.ManualFollowups = s.collectManualFollowups(req.Env, inv, depsByHost, nil)
	plan.OK = len(plan.BlockingReasons) == 0
	return RedactUninstallPlan(plan), nil
}

// Apply executes unlocked pre-checks in exact spec order, then acquires the exclusive data
// lifecycle lock, re-verifies state, and executes Phase A and Phase B with journal checkpoints.
func (s *UninstallService) Apply(ctx context.Context, req port.UninstallRequest) (port.UninstallReport, int, error) {
	failReport := func(code, msg string, exitCode int, runID string, resumed bool, journalPath string, steps []port.UninstallStepResult, followups []string) (port.UninstallReport, int, error) {
		if steps == nil {
			steps = []port.UninstallStepResult{}
		}
		if followups == nil {
			followups = []string{}
		}
		rep := port.UninstallReport{
			OK:              false,
			ErrorCode:       code,
			Error:           msg,
			RunID:           runID,
			Resumed:         resumed,
			JournalPath:     journalPath,
			Steps:           steps,
			ManualFollowups: followups,
		}
		return RedactUninstallReport(rep), exitCode, errors.New(msg)
	}

	if s.hostStore == nil || s.cleaner == nil {
		return failReport("unavailable", "uninstall service dependencies unavailable", 1, "", req.Resume, "", nil, nil)
	}

	// Pre-check (1): validate arguments.
	expectedRunID := strings.TrimSpace(req.ExpectedRunID)
	if !req.Resume && expectedRunID != "" {
		return failReport("invalid_args", "--expected-run-id requires --resume", 2, "", false, "", nil, nil)
	}
	reqHosts, err := normalizeUninstallHosts(req.Hosts, req.HostsExplicit)
	if err != nil {
		return failReport("invalid_args", err.Error(), 2, "", req.Resume, "", nil, nil)
	}

	// Pre-check (2)-(5): pure read-only, unlocked.
	pre, code, exitCode, pErr := s.runPreCheck(req, reqHosts, expectedRunID, "")
	if pErr != nil {
		return failReport(code, pErr.Error(), exitCode, pre.runID, req.Resume, "", nil, nil)
	}

	if s.beforeLockHook != nil {
		s.beforeLockHook()
	}

	// Acquire L1a exclusive data lease covering Phase A + Phase B.
	lease, lErr := s.cleaner.AcquireDataExclusiveLock()
	if lErr != nil {
		errCode := "lock_error"
		if errors.Is(lErr, port.ErrUninstallInProgress) {
			errCode = "uninstall_in_progress"
		}
		return failReport(errCode, lErr.Error(), 1, pre.runID, req.Resume, "", nil, nil)
	}
	defer lease.Release()

	// In-lock re-verification (same RunID, expectedRunID, request, canonical targets, dependencies).
	mustRunID := ""
	if req.Resume {
		mustRunID = pre.journal.RunID
	}
	locked, code, exitCode, pErr := s.runPreCheck(req, reqHosts, expectedRunID, mustRunID)
	if pErr != nil {
		return failReport(code, pErr.Error(), exitCode, locked.runID, req.Resume, "", nil, nil)
	}

	nowUnix := func() int64 { return time.Now().Unix() }
	journalPath := ""
	if locked.targets.DataDir != "" {
		journalPath = filepath.Join(locked.targets.DataDir, "uninstall-journal.json")
	}

	var journal port.UninstallJournal
	if req.Resume {
		journal = locked.journal
	} else {
		runID, rErr := generateRandomHex(16)
		if rErr != nil {
			return failReport("internal_error", fmt.Sprintf("generate run id: %v", rErr), 1, "", false, "", nil, nil)
		}
		ts := nowUnix()
		eff := locked.eff
		frozenT := locked.targets
		binSHA, binPubGen, binFileID, frozenPath, snapErr := s.cleaner.SnapshotManagedBinaryAndPath()
		if snapErr != nil {
			return failReport("snapshot_failed", fmt.Sprintf("snapshot managed binary and path: %v", snapErr), 1, runID, false, journalPath, nil, nil)
		}
		frozenT.BinaryFrozen = true
		frozenT.FrozenBinarySHA256 = binSHA
		frozenT.FrozenBinaryPublishGenID = binPubGen
		frozenT.FrozenBinaryFileIdentity = binFileID
		frozenT.FrozenPath = frozenPath
		eff.ResolvedTargets = frozenT
		journal = port.UninstallJournal{
			SchemaVersion: 1,
			RunID:         runID,
			StartedAtUnix: ts,
			UpdatedAtUnix: ts,
			Request:       eff,
			Steps:         port.BuildInitialUninstallJournalSteps(eff, s.daemonCtrl != nil),
		}
		if sErr := s.cleaner.SaveJournal(journal); sErr != nil {
			return failReport("journal_write_failed", fmt.Sprintf("save uninstall journal: %v", sErr), 1, runID, false, journalPath, nil, nil)
		}
	}

	saveJournal := func() error {
		journal.UpdatedAtUnix = nowUnix()
		return s.cleaner.SaveJournal(journal)
	}
	markRemainingBlocked := func(startIdx int, reason string) {
		ts := nowUnix()
		for i := startIdx; i < len(journal.Steps); i++ {
			st := &journal.Steps[i]
			if st.Status == "pending" || st.Status == "" {
				st.Status = "blocked_by_prior_failure"
				if st.Message == "" {
					st.Message = reason
				}
				st.UpdatedAtUnix = ts
			}
		}
	}
	markPhaseBBlocked := func(reason string) {
		ts := nowUnix()
		for i := range journal.Steps {
			st := &journal.Steps[i]
			if st.Phase == "phase_b" && (st.Status == "pending" || st.Status == "" || st.Status == "failed") {
				st.Status = "blocked_by_prior_failure"
				st.Message = reason
				st.UpdatedAtUnix = ts
			}
		}
	}

	eff := journal.Request
	frozenTargets := journal.Request.ResolvedTargets
	phaseAFailed := false
	daemonFlushUnverified := false
	phaseAErrMsg := ""
	preservedHostBackups := false
	var receiptsToRemove []string
	var manualFollowups []string
	manualActionRequired := false

	// Phase A: best-effort host unwiring for all selected hosts.
	for i := range journal.Steps {
		step := &journal.Steps[i]
		if step.Phase != "phase_a" || !strings.HasPrefix(step.ID, "host.") {
			continue
		}
		h := step.Target
		dep, depErr := s.hostStore.InspectHostDependencies(h)
		if depErr != nil {
			dep = port.HostDependencySnapshot{Host: h, ProbeComplete: false, ProbeError: depErr.Error()}
		}

		if req.Resume && isHostTerminalSuccess(step.Status) {
			needs := hostNeedsReunwire(dep, *step)
			if !needs && h == "pi" && step.PiRestoreAction != "replaced_source" {
				if ws, wsErr := s.hostStore.InspectWireState("pi"); wsErr != nil || ws.Present {
					needs = true
				}
			}
			if !needs {
				if step.Status == "partial_foreign_preserved" && dep.BackupAvailable && h != "pi" {
					preservedHostBackups = true
				}
				continue
			}
		}

		// Persist Pi restore multiset before the first unwire attempt; never overwrite on resume.
		if h == "pi" && step.PiRestoreAction == "" && dep.PiRestoreAction != "" {
			step.PiRestoreAction = dep.PiRestoreAction
			step.ExpectedRestoredSources = append([]string{}, dep.PendingRestoreDigests...)
		}
		step.Status = "in_progress"
		step.UpdatedAtUnix = nowUnix()
		if sErr := saveJournal(); sErr != nil {
			markRemainingBlocked(i+1, "journal write failed")
			return failReport("journal_write_failed", sErr.Error(), 1, journal.RunID, req.Resume, journalPath, journalStepsToResults(journal.Steps), manualFollowups)
		}

		uRes, uErr := s.hostStore.UnwireForUninstall(h, port.HostUninstallOptions{
			DataLease:               lease,
			FrozenTargets:           &frozenTargets,
			PiRestoreAction:         step.PiRestoreAction,
			ExpectedRestoredDigests: step.ExpectedRestoredSources,
			DeferBackupRemoval:      true,
		})
		if uErr != nil || uRes.Status == "failed" {
			step.Status = "failed"
			if uErr != nil {
				step.Message = uErr.Error()
			} else {
				step.Message = uRes.Message
			}
			phaseAFailed = true
			if phaseAErrMsg == "" {
				phaseAErrMsg = fmt.Sprintf("%s failed: %s", step.ID, step.Message)
			}
		} else {
			if uRes.Status != "" {
				step.Status = uRes.Status
			} else {
				step.Status = "done"
			}
			step.Message = uRes.Message
		}
		step.RestoredBackup = uRes.RestoredBackup
		step.AffectedPaths = append([]string{}, uRes.AffectedPaths...)
		if h != "pi" && len(uRes.RemainingBackups) > 0 {
			preservedHostBackups = true
		}
		if h != "pi" && step.Status == "partial_foreign_preserved" {
			afterDep, _ := s.hostStore.InspectHostDependencies(h)
			if afterDep.BackupAvailable {
				preservedHostBackups = true
			}
		}
		step.UpdatedAtUnix = nowUnix()
		if sErr := saveJournal(); sErr != nil {
			markRemainingBlocked(i+1, "journal write failed")
			return failReport("journal_write_failed", sErr.Error(), 1, journal.RunID, req.Resume, journalPath, journalStepsToResults(journal.Steps), manualFollowups)
		}
	}

	// Phase A: unconditional flush-verified daemon shutdown with pre-IPC latch.
	for i := range journal.Steps {
		step := &journal.Steps[i]
		if step.ID != "daemon.shutdown" || s.daemonCtrl == nil {
			continue
		}

		if step.UnresolvedFlushFailure {
			resolved, rid, errMsg := s.resolveLatchedDaemonStep(ctx, step, saveJournal)
			if rid != "" {
				receiptsToRemove = appendUniqueStr(receiptsToRemove, rid)
			}
			if !resolved {
				step.Status = "failed"
				step.Message = errMsg
				step.UpdatedAtUnix = nowUnix()
				daemonFlushUnverified = true
				phaseAFailed = true
				phaseAErrMsg = errMsg
				_ = saveJournal()
				continue
			}
			step.UnresolvedFlushFailure = false
			step.Status = "done"
			step.Message = "verified isolated shutdown receipt for prior daemon instance"
			step.UpdatedAtUnix = nowUnix()
			if sErr := saveJournal(); sErr != nil {
				markRemainingBlocked(i+1, "journal write failed")
				return failReport("journal_write_failed", sErr.Error(), 1, journal.RunID, req.Resume, journalPath, journalStepsToResults(journal.Steps), manualFollowups)
			}
			// Always fall through to ensure no newer replacement daemon B is currently running
			// (even when !hasAnyPurge); if none is running, step.Status remains "done".
		} else if step.ShutdownRequestID != "" {
			receiptsToRemove = appendUniqueStr(receiptsToRemove, step.ShutdownRequestID)
		}

		reqID, rErr := generateRandomHex(16)
		if rErr != nil {
			step.Status = "failed"
			step.Message = rErr.Error()
			phaseAFailed = true
			phaseAErrMsg = rErr.Error()
			_ = saveJournal()
			continue
		}
		latched := false
		var latchSaveErr error
		onBeforeIPC := func(info port.DaemonTargetInfo) error {
			if info.PID <= 0 || strings.TrimSpace(info.InstanceID) == "" {
				return errors.New("daemon target missing pid or instanceId")
			}
			prev := *step
			step.Status = "in_progress"
			step.ShutdownRequestID = reqID
			step.DaemonInstanceID = info.InstanceID
			step.DaemonInstancePID = info.PID
			step.UnresolvedFlushFailure = true
			step.UpdatedAtUnix = nowUnix()
			if sErr := saveJournal(); sErr != nil {
				*step = prev
				latchSaveErr = sErr
				return sErr
			}
			latched = true
			return nil
		}

		dRes, dErr := s.daemonCtrl.Shutdown(ctx, reqID, onBeforeIPC)
		if latchSaveErr != nil && !latched {
			markRemainingBlocked(i+1, "journal write failed")
			return failReport("journal_write_failed", latchSaveErr.Error(), 1, journal.RunID, req.Resume, journalPath, journalStepsToResults(journal.Steps), manualFollowups)
		}
		if dErr == nil && dRes.Action == "shutdown" {
			step.UnresolvedFlushFailure = false
			step.Status = "done"
			step.Message = dRes.Message
			receiptsToRemove = appendUniqueStr(receiptsToRemove, reqID)
		} else if !latched && dErr == nil && (dRes.Action == "not_running" || dRes.Action == "removed_stale_socket") {
			if dRes.Action == "removed_stale_socket" {
				step.Status = "done"
				step.Message = dRes.Message
			} else if step.Status != "done" {
				step.Status = "skipped"
				step.Message = dRes.Message
			}
		} else {
			step.Status = "failed"
			switch {
			case dRes.Reason != "":
				step.Message = dRes.Reason
			case dErr != nil:
				step.Message = dErr.Error()
			default:
				step.Message = dRes.Message
			}
			if latched || dRes.Reason == "legacy_v1_no_flush_receipt" || dRes.Reason == "flush_unverified" {
				daemonFlushUnverified = true
			}
			phaseAFailed = true
			phaseAErrMsg = fmt.Sprintf("daemon.shutdown failed: %s", step.Message)
		}
		step.UpdatedAtUnix = nowUnix()
		if sErr := saveJournal(); sErr != nil {
			markRemainingBlocked(i+1, "journal write failed")
			return failReport("journal_write_failed", sErr.Error(), 1, journal.RunID, req.Resume, journalPath, journalStepsToResults(journal.Steps), manualFollowups)
		}
	}

	if phaseAFailed {
		markPhaseBBlocked("blocked by Phase A failure")
		_ = saveJournal()
		errCode := "partial_failure"
		if daemonFlushUnverified {
			errCode = "daemon_flush_unverified"
		}
		return failReport(errCode, phaseAErrMsg, 1, journal.RunID, req.Resume, journalPath, journalStepsToResults(journal.Steps), manualFollowups)
	}

	// Re-inspect all 4 hosts after Phase A (e.g. Pi may have restored a custom package referencing managed binary).
	postDeps, _ := s.inspectAllHosts()
	// Protect preserved backups across ALL 4 hosts (including unselected hosts during --hosts <subset> --purge all).
	for _, h := range canonicalUninstallHosts {
		dep := postDeps[h]
		if !dep.BackupAvailable {
			continue
		}
		if h != "pi" || !slices.Contains(eff.Hosts, "pi") {
			preservedHostBackups = true
		}
	}
	preserveWireState := len(eff.Hosts) < len(canonicalUninstallHosts)
	if hasAnyPurge(eff) {
		if reasons := checkAllDependenciesForPurge(eff, postDeps); len(reasons) > 0 {
			msg := strings.Join(reasons, "; ")
			markPhaseBBlocked(msg)
			_ = saveJournal()
			return failReport("partial_failure", "active_hosts_depend_on_target: "+msg, 1, journal.RunID, req.Resume, journalPath, journalStepsToResults(journal.Steps), manualFollowups)
		}

		// Acquire Phase B exclusive domain locks strictly in L1b -> L2 -> L3 order.
		needBinary := eff.PurgeBinary || eff.PurgeAll
		needCache := eff.PurgeCache || eff.PurgeBinary || eff.PurgePiPackage || eff.PurgeAll
		needConfig := eff.PurgeConfig || eff.PurgeAll
		unlockDomains, dLockErr := s.cleaner.AcquirePurgeDomainLocks(needBinary, needCache, needConfig)
		if dLockErr != nil {
			markPhaseBBlocked(dLockErr.Error())
			_ = saveJournal()
			errCode := "lock_error"
			if errors.Is(dLockErr, port.ErrUninstallInProgress) {
				errCode = "uninstall_in_progress"
			}
			return failReport(errCode, dLockErr.Error(), 1, journal.RunID, req.Resume, journalPath, journalStepsToResults(journal.Steps), manualFollowups)
		}
		defer unlockDomains()

		// Protect deferred pi-wire.json and verified shutdown receipts until finalization succeeds.
		var protectedPaths []string
		if frozenTargets.DataDir != "" {
			protectedPaths = append(protectedPaths, filepath.Join(frozenTargets.DataDir, "backups", "pi-wire.json"))
		}
		if frozenTargets.CacheDir != "" {
			for _, rid := range receiptsToRemove {
				protectedPaths = append(protectedPaths, filepath.Join(frozenTargets.CacheDir, "daemon-shutdown-receipt-"+rid+".json"))
			}
		}

		for i := range journal.Steps {
			step := &journal.Steps[i]
			if step.Phase != "phase_b" {
				continue
			}
			if req.Resume && (step.Status == "done" || step.Status == "skipped") {
				continue
			}
			step.Status = "in_progress"
			step.UpdatedAtUnix = nowUnix()
			if sErr := saveJournal(); sErr != nil {
				markRemainingBlocked(i+1, "journal write failed")
				return failReport("journal_write_failed", sErr.Error(), 1, journal.RunID, req.Resume, journalPath, journalStepsToResults(journal.Steps), manualFollowups)
			}

			pOpts := port.PurgeOptions{
				DataLease:             lease,
				FrozenTargets:         &frozenTargets,
				PreserveBackups:       preservedHostBackups,
				PreserveWireState:     preserveWireState,
				ProtectedPaths:        protectedPaths,
				IsResume:              req.Resume,
				BinaryDeleteAttempted: step.BinaryDeleteAttempted,
				BinaryRemoved:         step.BinaryRemoved,
			}
			if step.Target == "binary" {
				pOpts.CheckpointBinaryDeleteAttempted = func() error {
					step.BinaryDeleteAttempted = true
					step.UpdatedAtUnix = nowUnix()
					return saveJournal()
				}
				pOpts.CheckpointBinaryRemoved = func(removedPath string) error {
					step.BinaryRemoved = true
					step.AffectedPaths = appendUniqueStr(step.AffectedPaths, removedPath)
					step.UpdatedAtUnix = nowUnix()
					return saveJournal()
				}
			}
			pRes := s.cleaner.PurgeTarget(step.Target, pOpts)
			step.Status = pRes.Status
			step.Message = pRes.Message
			for _, rp := range pRes.RemovedPaths {
				step.AffectedPaths = appendUniqueStr(step.AffectedPaths, rp)
			}
			step.PreservedPaths = append([]string{}, pRes.PreservedPaths...)
			step.UpdatedAtUnix = nowUnix()
			manualFollowups = append(manualFollowups, pRes.ManualFollowups...)

			if pRes.Status == "manual_required" {
				manualActionRequired = true
			}
			if pRes.Status == "failed" {
				markRemainingBlocked(i+1, fmt.Sprintf("blocked by %s failure", step.ID))
				_ = saveJournal()
				return failReport("partial_failure", fmt.Sprintf("%s failed: %s", step.ID, pRes.Message), 1, journal.RunID, req.Resume, journalPath, journalStepsToResults(journal.Steps), manualFollowups)
			}
			if sErr := saveJournal(); sErr != nil {
				markRemainingBlocked(i+1, "journal write failed")
				return failReport("journal_write_failed", sErr.Error(), 1, journal.RunID, req.Resume, journalPath, journalStepsToResults(journal.Steps), manualFollowups)
			}
		}
	}

	// Finalize: remove deferred host backups (e.g. pi-wire.json), run secondary data_residuals cleanup,
	// remove isolated receipts, reconcile PreservedPaths across BOTH success and failure reports, and
	// remove the uninstall journal ONLY after all Finalize actions succeed.
	trackedByStep := buildTrustedTrackedPreservedPaths(journal.Steps, eff, frozenTargets, receiptsToRemove, postDeps)
	deletedPaths := map[string]bool{}
	var finalizeErrs []string

	piBackupPath := ""
	if slices.Contains(eff.Hosts, "pi") && frozenTargets.DataDir != "" {
		piBackupPath = filepath.Join(frozenTargets.DataDir, "backups", "pi-wire.json")
	}

	hostFinalizeFailed := false
	for _, h := range eff.Hosts {
		if fErr := s.hostStore.FinalizeHostUninstall(h, lease); fErr != nil {
			hostFinalizeFailed = true
			finalizeErrs = append(finalizeErrs, fmt.Sprintf("finalize %s: %v", h, fErr))
		} else if h == "pi" && piBackupPath != "" {
			deletedPaths[piBackupPath] = true
		}
	}

	var secondResiduals *port.PurgeStepResult
	if eff.PurgeAll && !preservedHostBackups && !hostFinalizeFailed {
		// Remove now-empty backups directory and any remaining residuals after deferred pi-wire.json is removed.
		sr := s.cleaner.PurgeTarget("data_residuals", port.PurgeOptions{
			DataLease:         lease,
			FrozenTargets:     &frozenTargets,
			PreserveBackups:   false,
			PreserveWireState: true,
		})
		secondResiduals = &sr
		if sr.Status == "manual_required" {
			manualActionRequired = true
		}
	}

	if s.daemonCtrl != nil {
		for _, rid := range receiptsToRemove {
			if rmErr := s.daemonCtrl.RemoveShutdownReceipt(rid); rmErr != nil {
				finalizeErrs = append(finalizeErrs, fmt.Sprintf("remove shutdown receipt %s: %v", rid, rmErr))
			} else if frozenTargets.CacheDir != "" {
				rp := filepath.Join(frozenTargets.CacheDir, "daemon-shutdown-receipt-"+rid+".json")
				deletedPaths[rp] = true
			}
		}
	}

	reconciledSteps, extraFollowups, reconcileErrs := reconcilePreservedPaths(
		journal.Steps,
		trackedByStep,
		secondResiduals,
		deletedPaths,
	)
	journal.Steps = reconciledSteps
	for _, mf := range extraFollowups {
		manualFollowups = appendUniqueStr(manualFollowups, mf)
	}
	finalizeErrs = append(finalizeErrs, reconcileErrs...)

	if len(finalizeErrs) > 0 {
		// Preserve uninstall journal on disk so the user can retry with --resume.
		_ = saveJournal()
		inv := s.cleaner.InspectPurgeTargets(req.CWD)
		manualFollowups = s.collectManualFollowups(req.Env, inv, postDeps, manualFollowups)
		return failReport(
			"finalize_failed",
			strings.Join(finalizeErrs, "; "),
			1,
			journal.RunID,
			req.Resume,
			journalPath,
			journalStepsToResults(journal.Steps),
			manualFollowups,
		)
	}

	if rErr := s.cleaner.RemoveJournal(); rErr != nil {
		inv := s.cleaner.InspectPurgeTargets(req.CWD)
		manualFollowups = s.collectManualFollowups(req.Env, inv, postDeps, manualFollowups)
		return failReport(
			"journal_remove_failed",
			fmt.Sprintf("remove uninstall journal: %v", rErr),
			1,
			journal.RunID,
			req.Resume,
			journalPath,
			journalStepsToResults(journal.Steps),
			manualFollowups,
		)
	}

	inv := s.cleaner.InspectPurgeTargets(req.CWD)
	manualFollowups = s.collectManualFollowups(req.Env, inv, postDeps, manualFollowups)

	rep := port.UninstallReport{
		OK:                   true,
		RunID:                journal.RunID,
		Resumed:              req.Resume,
		JournalPath:          journalPath,
		ManualActionRequired: manualActionRequired,
		Steps:                journalStepsToResults(journal.Steps),
		ManualFollowups:      manualFollowups,
	}
	return RedactUninstallReport(rep), 0, nil
}

type uninstallPreCheck struct {
	journal port.UninstallJournal
	runID   string
	eff     port.UninstallJournalRequest
	targets port.UninstallJournalTargets
	deps    map[string]port.HostDependencySnapshot
}

func (s *UninstallService) runPreCheck(
	req port.UninstallRequest,
	reqHosts []string,
	expectedRunID string,
	mustRunID string,
) (uninstallPreCheck, string, int, error) {
	var out uninstallPreCheck

	// (2) Read-only LoadJournal & semantic consistency check & determine effective request.
	journal, hasJournal, jErr := s.cleaner.LoadJournal()
	if jErr != nil {
		return out, "journal_error", 1, fmt.Errorf("load uninstall journal: %w", jErr)
	}
	if hasJournal {
		if vErr := port.ValidateUninstallJournal(journal, s.daemonCtrl != nil); vErr != nil {
			return out, "journal_error", 1, fmt.Errorf("invalid uninstall journal: %w — inspect or remove uninstall-journal.json manually", vErr)
		}
		out.journal = journal
		out.runID = journal.RunID
	}

	if req.Resume {
		if !hasJournal {
			return out, "no_uninstall_journal", 2, errors.New("no unfinished uninstall journal found to resume")
		}
		if expectedRunID != "" && journal.RunID != expectedRunID {
			return out, "resume_run_id_mismatch", 2, fmt.Errorf("journal runId %q does not match --expected-run-id %q", journal.RunID, expectedRunID)
		}
		if mustRunID != "" && journal.RunID != mustRunID {
			return out, "resume_run_id_mismatch", 2, fmt.Errorf("journal runId changed concurrently from %q to %q", mustRunID, journal.RunID)
		}
		if req.HostsExplicit {
			jHosts, err := normalizeUninstallHosts(journal.Request.Hosts, true)
			if err != nil || !slices.Equal(reqHosts, jHosts) {
				return out, "resume_plan_mismatch", 2, errors.New("--hosts does not match the unfinished uninstall journal")
			}
		}
		if req.PurgeExplicit {
			if req.PurgeCache != journal.Request.PurgeCache ||
				req.PurgeConfig != journal.Request.PurgeConfig ||
				req.PurgePiPackage != journal.Request.PurgePiPackage ||
				req.PurgeBinary != journal.Request.PurgeBinary ||
				req.PurgeAll != journal.Request.PurgeAll {
				return out, "resume_plan_mismatch", 2, errors.New("purge flags do not match the unfinished uninstall journal")
			}
		}
		out.eff = journal.Request
	} else {
		if hasJournal {
			return out, "unfinished_uninstall_journal", 2, fmt.Errorf("unfinished uninstall journal %q exists; pass --resume to continue", journal.RunID)
		}
		out.eff = port.UninstallJournalRequest{
			Hosts:          reqHosts,
			PurgeCache:     req.PurgeCache,
			PurgeConfig:    req.PurgeConfig,
			PurgePiPackage: req.PurgePiPackage,
			PurgeBinary:    req.PurgeBinary,
			PurgeAll:       req.PurgeAll,
		}
	}

	// (3) Verify --confirm-purge against effective request.
	if hasAnyPurge(out.eff) && !req.ConfirmPurge {
		return out, "purge_confirmation_required", 2, errors.New("purge options require explicit --confirm-purge")
	}

	// (4) Assemble canonical resolvedTargets & verify socket validity and resume_target_drift.
	depsByHost, _ := s.inspectAllHosts()
	out.deps = depsByHost
	targets := s.cleaner.ResolveBaseTargets()
	if strings.TrimSpace(targets.SocketPathError) != "" {
		return out, "invalid_socket_path", 2, errors.New(targets.SocketPathError)
	}
	for _, h := range out.eff.Hosts {
		dep := depsByHost[h]
		targets.HostSettings[h] = dep.SettingsPath
		targets.ResolvedHostSettingsTargets[h] = dep.ResolvedSettingsTarget
		targets.HostHooks[h] = dep.HooksPath
		targets.ResolvedHostHooksTargets[h] = dep.ResolvedHooksTarget
		targets.HostSkills[h] = dep.SkillPath
	}
	out.targets = targets

	if req.Resume {
		if drift := diffUninstallTargets(out.eff.Hosts, journal.Request.ResolvedTargets, targets); drift != "" {
			return out, "resume_target_drift", 2, fmt.Errorf("uninstall target drifted before resume: %s", drift)
		}
	} else if hasAnyPurge(out.eff) {
		if targets.DataDir == "" {
			return out, "invalid_args", 2, errors.New("cannot resolve canonical data directory")
		}
		if (out.eff.PurgeCache || out.eff.PurgeAll) && targets.CacheDir == "" {
			return out, "invalid_args", 2, errors.New("cannot resolve canonical cache directory")
		}
		if (out.eff.PurgeConfig || out.eff.PurgeAll) && targets.ConfigDir == "" {
			return out, "invalid_args", 2, errors.New("cannot resolve canonical config directory")
		}
		if (out.eff.PurgePiPackage || out.eff.PurgeAll) && targets.PiPackageDir == "" {
			return out, "invalid_args", 2, errors.New("cannot resolve canonical pi-package directory")
		}
		if (out.eff.PurgeBinary || out.eff.PurgeAll) && targets.StableBinaryPath == "" {
			return out, "invalid_args", 2, errors.New("cannot resolve canonical stable binary path")
		}
	}

	// (5) Cross-host dependency check against unselected hosts.
	if reasons := checkUnselectedDependencies(out.eff, depsByHost); len(reasons) > 0 {
		return out, "active_hosts_depend_on_target", 2, errors.New(strings.Join(reasons, "; "))
	}

	return out, "", 0, nil
}

func (s *UninstallService) resolveLatchedDaemonStep(ctx context.Context, step *port.UninstallJournalStep, saveJournal func() error) (resolved bool, receiptID string, errMsg string) {
	reqID := strings.TrimSpace(step.ShutdownRequestID)
	instID := strings.TrimSpace(step.DaemonInstanceID)
	pid := step.DaemonInstancePID
	if reqID == "" || instID == "" || pid <= 0 {
		return false, "", "daemon_flush_unverified: missing or invalid latched requestId, instanceId, or pid"
	}

	receipt, found, rErr := s.daemonCtrl.InspectLastShutdownReceipt(reqID, instID)
	pidDead := s.daemonCtrl.IsPIDDead(pid)
	if rErr == nil && found && isVerifiedShutdownReceipt(receipt, reqID, instID, pid) && pidDead {
		return true, reqID, ""
	}
	if pidDead {
		return false, "", fmt.Sprintf("daemon_flush_unverified: prior daemon instance %s (pid=%d) exited without a verified flush receipt for request %s", instID, pid, reqID)
	}

	// Original PID may still be alive; allow retry ONLY with a fresh requestId when hello matches exact InstanceID and PID.
	retryReqID, genErr := generateRandomHex(16)
	if genErr != nil {
		return false, "", fmt.Sprintf("daemon_flush_unverified: generate retry requestId: %v", genErr)
	}
	dRes, dErr := s.daemonCtrl.Shutdown(ctx, retryReqID, func(info port.DaemonTargetInfo) error {
		if info.InstanceID != instID || info.PID != pid {
			return fmt.Errorf("daemon_flush_unverified: active daemon instance %s (pid=%d) does not match latched instance %s (pid=%d)", info.InstanceID, info.PID, instID, pid)
		}
		prev := *step
		step.ShutdownRequestID = retryReqID
		step.UpdatedAtUnix = time.Now().Unix()
		if saveJournal != nil {
			if sErr := saveJournal(); sErr != nil {
				*step = prev
				return sErr
			}
		}
		return nil
	})
	if dErr == nil && dRes.Action == "shutdown" {
		receipt2, found2, rErr2 := s.daemonCtrl.InspectLastShutdownReceipt(retryReqID, instID)
		if rErr2 == nil && found2 && isVerifiedShutdownReceipt(receipt2, retryReqID, instID, pid) && s.daemonCtrl.IsPIDDead(pid) {
			return true, retryReqID, ""
		}
	}
	if dErr != nil {
		return false, "", dErr.Error()
	}
	return false, "", fmt.Sprintf("daemon_flush_unverified: unable to verify flush receipt for latched daemon instance %s (action=%s reason=%s)", instID, dRes.Action, dRes.Reason)
}

func isVerifiedShutdownReceipt(r port.DaemonShutdownReceipt, reqID, instID string, pid int) bool {
	if pid <= 0 || !r.OK || r.TimedOut || r.Panicked || r.ConnDrainTimedOut || r.CleanupSockErr != "" {
		return false
	}
	if len(r.StageErrors) > 0 || len(r.PersistenceErrors) > 0 {
		return false
	}
	if r.RequestID != reqID || r.InstanceID != instID || r.PID != pid {
		return false
	}
	return true
}

func (s *UninstallService) inspectAllHosts() (map[string]port.HostDependencySnapshot, []port.HostDependencySnapshot) {
	byHost := make(map[string]port.HostDependencySnapshot, len(canonicalUninstallHosts))
	list := make([]port.HostDependencySnapshot, 0, len(canonicalUninstallHosts))
	for _, h := range canonicalUninstallHosts {
		dep, err := s.hostStore.InspectHostDependencies(h)
		if err != nil {
			dep = port.HostDependencySnapshot{
				Host:                   h,
				ProbeComplete:          false,
				ProbeError:             err.Error(),
				PrimarySlotOwnership:   "unknown",
				BoundBinaryPaths:       []string{},
				ActiveArtifacts:        []string{},
				PendingRestoreDigests:  []string{},
				ObservedPackageDigests: []string{},
			}
		}
		byHost[h] = dep
		list = append(list, dep)
	}
	return byHost, list
}

func (s *UninstallService) collectManualFollowups(
	env map[string]string,
	inv port.PurgeTargetInventory,
	deps map[string]port.HostDependencySnapshot,
	existing []string,
) []string {
	out := append([]string{}, existing...)
	if inv.WorkspaceConfigExists {
		out = appendUniqueStr(out, fmt.Sprintf("Workspace config is not removed automatically: %s", inv.WorkspaceConfigPath))
	}
	if inv.HasCustomLocales && inv.ConfigDir != "" {
		out = appendUniqueStr(out, fmt.Sprintf("Custom locales directory is preserved: %s", filepath.Join(inv.ConfigDir, "locales")))
	}
	if inv.HasUnrelatedConfigCopies {
		out = appendUniqueStr(out, fmt.Sprintf("Custom files in config directory are preserved (%d file(s))", len(inv.CustomConfigFiles)))
	}
	for _, ext := range inv.ExternalPathBinaries {
		out = appendUniqueStr(out, fmt.Sprintf("External binary on PATH is not removed automatically: %s", ext))
	}
	if inv.DirsOverlap {
		out = appendUniqueStr(out, "Configured XDG directories overlap or nest; only whitelisted agent-hud files are removed")
	}
	if dep, ok := deps["codex"]; ok && dep.PluginEnabled {
		out = appendUniqueStr(out, "Codex plugin agent-hud is enabled; disable it inside Codex if you no longer use agent-hud")
	}
	if s.binInspector != nil {
		st := s.binInspector.InspectBinary(s.version, env)
		if st.PathShadowed && st.PathResolved != "" {
			out = appendUniqueStr(out, fmt.Sprintf("Another agent-hud binary shadows the managed path: %s", st.PathResolved))
		}
	}
	if out == nil {
		return []string{}
	}
	return out
}

func normalizeUninstallHosts(hosts []string, explicit bool) ([]string, error) {
	if !explicit {
		return append([]string{}, canonicalUninstallHosts...), nil
	}
	if len(hosts) == 0 {
		return nil, errors.New("--hosts must specify at least one host")
	}
	selected := make(map[string]bool, len(hosts))
	for _, raw := range hosts {
		h := strings.ToLower(strings.TrimSpace(raw))
		if h == "all" {
			return append([]string{}, canonicalUninstallHosts...), nil
		}
		if !slices.Contains(canonicalUninstallHosts, h) {
			return nil, fmt.Errorf("unsupported host %q (expected all|claude|agy|pi|codex)", raw)
		}
		selected[h] = true
	}
	out := make([]string, 0, len(selected))
	for _, h := range canonicalUninstallHosts {
		if selected[h] {
			out = append(out, h)
		}
	}
	return out, nil
}

func hasAnyPurge(eff port.UninstallJournalRequest) bool {
	return eff.PurgeCache || eff.PurgeConfig || eff.PurgePiPackage || eff.PurgeBinary || eff.PurgeAll
}

func plannedPurgeTargets(eff port.UninstallJournalRequest) []string {
	var out []string
	if eff.PurgeCache || eff.PurgeAll {
		out = append(out, "cache")
	}
	if eff.PurgePiPackage || eff.PurgeAll {
		out = append(out, "pi_package")
	}
	if eff.PurgeConfig || eff.PurgeAll {
		out = append(out, "config")
	}
	if eff.PurgeAll {
		out = append(out, "data_residuals")
	}
	if eff.PurgeBinary || eff.PurgeAll {
		out = append(out, "binary")
	}
	return out
}

func hasJournalStep(steps []port.UninstallJournalStep, id string) bool {
	for _, st := range steps {
		if st.ID == id {
			return true
		}
	}
	return false
}

func fixedHostBackupFiles(dataDir, host string) []string {
	if strings.TrimSpace(dataDir) == "" {
		return nil
	}
	bkDir := filepath.Join(dataDir, "backups")
	switch host {
	case "claude":
		return []string{filepath.Join(bkDir, "claude-statusline.json")}
	case "agy":
		return []string{
			filepath.Join(bkDir, "agy-statusline.json"),
			filepath.Join(bkDir, "agy-hooks.json"),
		}
	case "codex":
		return []string{filepath.Join(bkDir, "codex-statusline.json")}
	case "pi":
		return []string{filepath.Join(bkDir, "pi-wire.json")}
	default:
		return nil
	}
}

func buildTrustedTrackedPreservedPaths(
	steps []port.UninstallJournalStep,
	eff port.UninstallJournalRequest,
	frozenTargets port.UninstallJournalTargets,
	receiptsToRemove []string,
	postDeps map[string]port.HostDependencySnapshot,
) map[string][]string {
	tracked := map[string][]string{}
	hasDataResiduals := hasJournalStep(steps, "purge.data_residuals")
	hasCache := hasJournalStep(steps, "purge.cache")

	// Deferred Pi backup: attribute to purge.data_residuals if present, otherwise host.pi.
	if slices.Contains(eff.Hosts, "pi") && strings.TrimSpace(frozenTargets.DataDir) != "" {
		piBk := filepath.Join(frozenTargets.DataDir, "backups", "pi-wire.json")
		targetStep := "host.pi"
		if hasDataResiduals {
			targetStep = "purge.data_residuals"
		}
		if hasJournalStep(steps, targetStep) {
			tracked[targetStep] = appendUniqueStr(tracked[targetStep], piBk)
		}
	}

	// Shutdown receipts: attribute to purge.cache if present, otherwise daemon.shutdown.
	if strings.TrimSpace(frozenTargets.CacheDir) != "" {
		targetStep := "daemon.shutdown"
		if hasCache {
			targetStep = "purge.cache"
		}
		if hasJournalStep(steps, targetStep) {
			for _, rid := range receiptsToRemove {
				if strings.TrimSpace(rid) == "" {
					continue
				}
				rp := filepath.Join(frozenTargets.CacheDir, "daemon-shutdown-receipt-"+rid+".json")
				tracked[targetStep] = appendUniqueStr(tracked[targetStep], rp)
			}
		}
	}

	// Retained backups from other hosts (or unselected Pi): attribute to purge.data_residuals if present,
	// else to the host's own step when present.
	if strings.TrimSpace(frozenTargets.DataDir) != "" {
		for _, h := range canonicalUninstallHosts {
			dep, ok := postDeps[h]
			if !ok || !dep.BackupAvailable {
				continue
			}
			if h == "pi" && slices.Contains(eff.Hosts, "pi") {
				continue
			}
			targetStep := "host." + h
			if hasDataResiduals {
				targetStep = "purge.data_residuals"
			}
			if !hasJournalStep(steps, targetStep) {
				continue
			}
			for _, bk := range fixedHostBackupFiles(frozenTargets.DataDir, h) {
				tracked[targetStep] = appendUniqueStr(tracked[targetStep], bk)
			}
		}
	}

	return tracked
}

// reconcilePreservedPaths reconciles step PreservedPaths, secondary data_residuals removals/followups,
// and disk existence across both successful and failed Finalize reports.
// Paths are removed from PreservedPaths ONLY when explicitly confirmed in deletedPaths (or
// secondResiduals.RemovedPaths) or when os.Lstat returns os.ErrNotExist.
func reconcilePreservedPaths(
	steps []port.UninstallJournalStep,
	trackedByStep map[string][]string,
	secondResiduals *port.PurgeStepResult,
	deletedPaths map[string]bool,
) (reconciled []port.UninstallJournalStep, extraFollowups []string, extraErrs []string) {
	reconciled = make([]port.UninstallJournalStep, len(steps))
	idxByID := make(map[string]int, len(steps))
	for i, st := range steps {
		cp := st
		cp.AffectedPaths = append([]string{}, st.AffectedPaths...)
		if cp.AffectedPaths == nil {
			cp.AffectedPaths = []string{}
		}
		cp.PreservedPaths = append([]string{}, st.PreservedPaths...)
		if cp.PreservedPaths == nil {
			cp.PreservedPaths = []string{}
		}
		cp.ExpectedRestoredSources = append([]string{}, st.ExpectedRestoredSources...)
		if cp.ExpectedRestoredSources == nil {
			cp.ExpectedRestoredSources = []string{}
		}
		reconciled[i] = cp
		idxByID[cp.ID] = i
	}

	resolveStepIdx := func(id string) (int, bool) {
		if idx, ok := idxByID[id]; ok {
			return idx, true
		}
		switch id {
		case "purge.data_residuals":
			idx, ok := idxByID["host.pi"]
			return idx, ok
		case "purge.cache":
			idx, ok := idxByID["daemon.shutdown"]
			return idx, ok
		default:
			return -1, false
		}
	}

	deleted := make(map[string]bool, len(deletedPaths)*2)
	for p, ok := range deletedPaths {
		if !ok || strings.TrimSpace(p) == "" {
			continue
		}
		deleted[p] = true
		deleted[filepath.Clean(p)] = true
	}

	if secondResiduals != nil {
		for _, rp := range secondResiduals.RemovedPaths {
			if strings.TrimSpace(rp) == "" {
				continue
			}
			deleted[rp] = true
			deleted[filepath.Clean(rp)] = true
			if idx, ok := idxByID["purge.data_residuals"]; ok {
				reconciled[idx].AffectedPaths = appendUniqueStr(reconciled[idx].AffectedPaths, rp)
			}
		}
		for _, mf := range secondResiduals.ManualFollowups {
			extraFollowups = appendUniqueStr(extraFollowups, mf)
		}
		if idx, ok := idxByID["purge.data_residuals"]; ok {
			for _, pp := range secondResiduals.PreservedPaths {
				reconciled[idx].PreservedPaths = appendUniqueStr(reconciled[idx].PreservedPaths, pp)
			}
		}
		if secondResiduals.Status == "failed" {
			msg := strings.TrimSpace(secondResiduals.Message)
			if msg == "" {
				msg = "secondary data_residuals purge failed"
			}
			extraErrs = append(extraErrs, "finalize data_residuals: "+msg)
		}
	}

	for stepID, pathsList := range trackedByStep {
		idx, ok := resolveStepIdx(stepID)
		if !ok {
			continue
		}
		for _, p := range pathsList {
			reconciled[idx].PreservedPaths = appendUniqueStr(reconciled[idx].PreservedPaths, p)
		}
	}

	for i := range reconciled {
		kept := make([]string, 0, len(reconciled[i].PreservedPaths))
		for _, p := range reconciled[i].PreservedPaths {
			if strings.TrimSpace(p) == "" {
				continue
			}
			if deleted[p] || deleted[filepath.Clean(p)] {
				continue
			}
			if _, statErr := os.Lstat(p); statErr != nil {
				if errors.Is(statErr, os.ErrNotExist) {
					continue
				}
				kept = append(kept, p)
				extraErrs = append(extraErrs, fmt.Sprintf("stat preserved path %s: %v", p, statErr))
				continue
			}
			kept = append(kept, p)
		}
		reconciled[i].PreservedPaths = kept
	}

	return reconciled, extraFollowups, extraErrs
}

func journalStepsToResults(steps []port.UninstallJournalStep) []port.UninstallStepResult {
	out := make([]port.UninstallStepResult, 0, len(steps))
	for _, st := range steps {
		ap := append([]string{}, st.AffectedPaths...)
		if ap == nil {
			ap = []string{}
		}
		pp := append([]string{}, st.PreservedPaths...)
		if pp == nil {
			pp = []string{}
		}
		out = append(out, port.UninstallStepResult{
			ID:             st.ID,
			Phase:          st.Phase,
			Target:         st.Target,
			Status:         st.Status,
			Message:        st.Message,
			RestoredBackup: st.RestoredBackup,
			AffectedPaths:  ap,
			PreservedPaths: pp,
		})
	}
	return out
}

func checkUnselectedDependencies(eff port.UninstallJournalRequest, deps map[string]port.HostDependencySnapshot) []string {
	if !hasAnyPurge(eff) {
		return nil
	}
	selected := make(map[string]bool, len(eff.Hosts))
	for _, h := range eff.Hosts {
		selected[h] = true
	}
	var reasons []string
	needBinary := eff.PurgeBinary || eff.PurgeAll
	needPiPkg := eff.PurgePiPackage || eff.PurgeAll
	needConfig := eff.PurgeConfig || eff.PurgeAll

	for _, h := range canonicalUninstallHosts {
		if selected[h] {
			continue
		}
		dep := deps[h]
		if !dep.ProbeComplete && (needBinary || needPiPkg || needConfig) {
			reasons = append(reasons, fmt.Sprintf("host %s dependency probe incomplete: %s", h, dep.ProbeError))
			continue
		}
		if needBinary && (dep.ReferencesManagedBinary || dep.ReferencesCurrentBinary) {
			reasons = append(reasons, fmt.Sprintf("unselected host %s still depends on the managed binary", h))
		}
		if needPiPkg && dep.ReferencesManagedPiPackage {
			reasons = append(reasons, fmt.Sprintf("unselected host %s still depends on the managed pi-package", h))
		}
		if (needConfig || eff.PurgeAll) && hostActivelyWired(dep) {
			reasons = append(reasons, fmt.Sprintf("unselected host %s is still actively configured for agent-hud", h))
		}
	}
	return reasons
}

func checkAllDependenciesForPurge(eff port.UninstallJournalRequest, deps map[string]port.HostDependencySnapshot) []string {
	var reasons []string
	needBinary := eff.PurgeBinary || eff.PurgeAll
	needPiPkg := eff.PurgePiPackage || eff.PurgeAll
	for _, h := range canonicalUninstallHosts {
		dep := deps[h]
		if !dep.ProbeComplete && (needBinary || needPiPkg) {
			reasons = append(reasons, fmt.Sprintf("host %s dependency probe incomplete after Phase A: %s", h, dep.ProbeError))
			continue
		}
		if needBinary && (dep.ReferencesManagedBinary || dep.ReferencesCurrentBinary) {
			reasons = append(reasons, fmt.Sprintf("host %s still depends on the managed binary after Phase A", h))
		}
		if needPiPkg && dep.ReferencesManagedPiPackage {
			reasons = append(reasons, fmt.Sprintf("host %s still depends on the managed pi-package after Phase A", h))
		}
	}
	return reasons
}

func hostActivelyWired(dep port.HostDependencySnapshot) bool {
	return dep.PrimarySlotOwnership == "owned" ||
		dep.HooksOwned ||
		dep.MCPOwned ||
		dep.PluginEnabled ||
		dep.ReferencesManagedBinary ||
		dep.ReferencesCurrentBinary ||
		dep.ReferencesManagedPiPackage
}

func isHostTerminalSuccess(status string) bool {
	return status == "done" || status == "skipped" || status == "partial_foreign_preserved"
}

func hostNeedsReunwire(dep port.HostDependencySnapshot, step port.UninstallJournalStep) bool {
	if !dep.ProbeComplete {
		return true
	}
	if dep.PrimarySlotOwnership == "owned" || dep.HooksOwned || dep.MCPOwned ||
		dep.SkillStatus == "installed_managed" || dep.SkillStatus == "outdated_managed" ||
		dep.ReferencesManagedPiPackage {
		return true
	}
	if dep.Host == "pi" && step.PiRestoreAction == "replaced_source" && len(step.ExpectedRestoredSources) > 0 {
		if !multisetContains(dep.ObservedPackageDigests, step.ExpectedRestoredSources) {
			return true
		}
	}
	return false
}

func multisetContains(observed, expected []string) bool {
	counts := make(map[string]int, len(observed))
	for _, d := range observed {
		counts[d]++
	}
	for _, d := range expected {
		if counts[d] <= 0 {
			return false
		}
		counts[d]--
	}
	return true
}

func diffUninstallTargets(hosts []string, want, got port.UninstallJournalTargets) string {
	check := func(label, a, b string) string {
		if !sameTargetPath(a, b) {
			return fmt.Sprintf("%s changed (%q -> %q)", label, a, b)
		}
		return ""
	}
	if d := check("configDir", want.ConfigDir, got.ConfigDir); d != "" {
		return d
	}
	if d := check("cacheDir", want.CacheDir, got.CacheDir); d != "" {
		return d
	}
	if d := check("dataDir", want.DataDir, got.DataDir); d != "" {
		return d
	}
	if d := check("stableBinaryPath", want.StableBinaryPath, got.StableBinaryPath); d != "" {
		return d
	}
	if d := check("socketPath", want.SocketPath, got.SocketPath); d != "" {
		if isLegacyRuntimeSocketDrift(want.SocketPath, got.SocketPath) {
			return fmt.Sprintf("%s; this journal was created with the legacy runtime socket path — resume with AGENT_HUD_SOCKET=%s or stop the old daemon manually", d, want.SocketPath)
		}
		return d
	}
	if d := check("piPackageDir", want.PiPackageDir, got.PiPackageDir); d != "" {
		return d
	}
	if want.UpdateStageDir != "" {
		if d := check("updateStageDir", want.UpdateStageDir, got.UpdateStageDir); d != "" {
			return d
		}
	}
	if want.FrozenPath != nil {
		if d := verifyFrozenPathParents(want.FrozenPath); d != "" {
			return d
		}
	}
	for _, h := range hosts {
		if d := check(h+".resolvedSettingsTarget", want.ResolvedHostSettingsTargets[h], got.ResolvedHostSettingsTargets[h]); d != "" {
			return d
		}
		if d := check(h+".resolvedHooksTarget", want.ResolvedHostHooksTargets[h], got.ResolvedHostHooksTargets[h]); d != "" {
			return d
		}
		if want.HostSkills[h] != "" || got.HostSkills[h] != "" {
			if d := check(h+".hostSkill", want.HostSkills[h], got.HostSkills[h]); d != "" {
				return d
			}
		}
	}
	return ""
}

func verifyFrozenPathParents(fp *port.FrozenPathManifest) string {
	if fp == nil {
		return ""
	}
	checkParent := func(label, targetPath string) string {
		if strings.TrimSpace(targetPath) == "" {
			return ""
		}
		parent := filepath.Dir(targetPath)
		fi, err := os.Lstat(parent)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return ""
			}
			return fmt.Sprintf("%s parent directory unreadable (%v)", label, err)
		}
		if fi.Mode()&os.ModeSymlink != 0 || !fi.IsDir() {
			return fmt.Sprintf("%s parent directory %q is symlink or non-directory", label, parent)
		}
		return ""
	}
	if d := checkParent("frozenPath.symlinkPath", fp.SymlinkPath); d != "" {
		return d
	}
	for i, rce := range fp.RCFiles {
		if d := checkParent(fmt.Sprintf("frozenPath.rcFiles[%d]", i), rce.Path); d != "" {
			return d
		}
	}
	return ""
}

func isLegacyRuntimeSocketDrift(wantSock, gotSock string) bool {
	wantSlash := filepath.ToSlash(wantSock)
	gotSlash := filepath.ToSlash(gotSock)
	if !strings.HasSuffix(wantSlash, "/agent-hud/daemon.sock") {
		return false
	}
	return strings.Contains(gotSlash, "/agent-hud/d-") || strings.Contains(gotSlash, "/ahud-")
}

func sameTargetPath(a, b string) bool {
	if a == "" && b == "" {
		return true
	}
	if a == "" || b == "" {
		return false
	}
	ca := filepath.Clean(a)
	cb := filepath.Clean(b)
	if runtime.GOOS == "windows" {
		return strings.EqualFold(ca, cb)
	}
	return ca == cb
}

func generateRandomHex(numBytes int) (string, error) {
	buf := make([]byte, numBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

func appendUniqueStr(slice []string, val string) []string {
	if val == "" || slices.Contains(slice, val) {
		return slice
	}
	return append(slice, val)
}
