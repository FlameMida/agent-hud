package app

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"github.com/FlameMida/agent-hud/internal/domain/config"
	"github.com/FlameMida/agent-hud/internal/domain/semver"
	"github.com/FlameMida/agent-hud/internal/port"
)

const (
	stage1TotalBudget     = 120 * time.Second
	inFlightLeaseSec      = int64(150)
	stage2LockWait        = 2 * time.Second
	earlyCleanupTimeout   = 2 * time.Second
	postApplyStageTimeout = 10 * time.Second
)

var (
	updateBackoffStages = []int64{300, 900, 3600, 14400}
	defaultUpdateMirror = []string{"https://gh-proxy.com", "https://ghfast.top"}
	reStageFileName     = regexp.MustCompile(`^\.stage-[0-9]+-[0-9]+-[0-9a-f]{8}\.(arc|bin|exe)$`)
)

// IsUpdateInCooldown is the single shared cooldown/backoff/in-flight-lease predicate consumed by
// both UpdateService (Stage 1) and RenderService (hot-path trigger gate).
//
// Spec formula:
//   - Backoff period (failureCount > 0): in cooldown iff now < nextAllowedUnix.
//   - Normal period (failureCount == 0): anchor = max(lastCheckUnix, lastAttemptUnix).
//     If anchor > 0 && nextAllowedUnix > 0 -> now < min(nextAllowedUnix, anchor+interval);
//     else if anchor > 0 -> now < anchor+interval;
//     else if nextAllowedUnix > 0 -> now < nextAllowedUnix;
//     else immediately due.
func IsUpdateInCooldown(state port.UpdateState, nowUnix int64, intervalHours int) (bool, string) {
	if intervalHours < 1 {
		intervalHours = 24
	}
	intervalSec := int64(intervalHours) * 3600
	if state.FailureCount > 0 {
		if state.NextAllowedUnix > 0 && nowUnix < state.NextAllowedUnix {
			return true, "backoff"
		}
		return false, ""
	}
	anchor := state.LastCheckUnix
	if state.LastAttemptUnix > anchor {
		anchor = state.LastAttemptUnix
	}
	var cutoff int64
	switch {
	case anchor > 0 && state.NextAllowedUnix > 0:
		cutoff = state.NextAllowedUnix
		if anchor+intervalSec < cutoff {
			cutoff = anchor + intervalSec
		}
	case anchor > 0:
		cutoff = anchor + intervalSec
	case state.NextAllowedUnix > 0:
		cutoff = state.NextAllowedUnix
	default:
		return false, ""
	}
	if nowUnix < cutoff {
		if state.PendingAttempt != nil && state.LastAction == "in_progress" && nowUnix < state.NextAllowedUnix {
			return true, "in_progress_lease"
		}
		return true, "cooldown"
	}
	return false, ""
}

func updateBackoffSec(failures int) int64 {
	if failures <= 0 {
		return updateBackoffStages[0]
	}
	idx := failures - 1
	if idx >= len(updateBackoffStages) {
		idx = len(updateBackoffStages) - 1
	}
	return updateBackoffStages[idx]
}

// UpdateService orchestrates Rules 0-6 of silent & explicit self-update over strict outbound ports.
type UpdateService struct {
	version    string
	cfgStore   port.ConfigStore
	fetcher    port.ReleaseFetcher
	verifier   port.ArchiveVerifier
	binary     port.BinaryInstaller
	stateStore port.UpdateStateStore
	postApply  port.PostApplyRunner
	pathCfg    port.PathConfigurator
	assets     port.ManagedAssetReconciler
	daemonCtrl port.DaemonController
	nowFn      func() time.Time
}

var _ port.UpdateUseCase = (*UpdateService)(nil)

// NewUpdateService constructs an UpdateService over outbound ports.
func NewUpdateService(
	version string,
	cfgStore port.ConfigStore,
	fetcher port.ReleaseFetcher,
	verifier port.ArchiveVerifier,
	binary port.BinaryInstaller,
	stateStore port.UpdateStateStore,
	postApply port.PostApplyRunner,
	pathCfg port.PathConfigurator,
	assets port.ManagedAssetReconciler,
	daemonCtrl port.DaemonController,
	nowFn func() time.Time,
) *UpdateService {
	if nowFn == nil {
		nowFn = time.Now
	}
	return &UpdateService{
		version:    version,
		cfgStore:   cfgStore,
		fetcher:    fetcher,
		verifier:   verifier,
		binary:     binary,
		stateStore: stateStore,
		postApply:  postApply,
		pathCfg:    pathCfg,
		assets:     assets,
		daemonCtrl: daemonCtrl,
		nowFn:      nowFn,
	}
}

func isValidHex64(s string) bool {
	if len(s) != 64 {
		return false
	}
	for i := 0; i < 64; i++ {
		c := s[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

func randomHexN(nBytes int) (string, error) {
	b := make([]byte, nBytes)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

func resolveMirrorsFromEnv(env map[string]string) (mirrors []string, mirrorFirst bool) {
	raw, exists := env["AGENT_HUD_MIRRORS"]
	if !exists {
		mirrors = append([]string{}, defaultUpdateMirror...)
	} else {
		trimmed := strings.TrimSpace(raw)
		lc := strings.ToLower(trimmed)
		if trimmed != "" && lc != "none" && lc != "off" {
			parts := strings.FieldsFunc(trimmed, func(r rune) bool {
				return r == ',' || r == ' ' || r == '\t' || r == '\n' || r == '\r'
			})
			for _, p := range parts {
				if p != "" {
					mirrors = append(mirrors, p)
				}
			}
		}
	}
	mf := strings.ToLower(strings.TrimSpace(env["AGENT_HUD_MIRROR_FIRST"]))
	mirrorFirst = mf == "1" || mf == "true" || mf == "yes"
	return mirrors, mirrorFirst
}

func releaseAssetNames(tag, goos, goarch string) (archiveAsset, rawBinAsset string) {
	if goos == "windows" {
		return fmt.Sprintf("agent-hud-%s-%s-%s.zip", tag, goos, goarch),
			fmt.Sprintf("agent-hud-%s-%s.exe", goos, goarch)
	}
	return fmt.Sprintf("agent-hud-%s-%s-%s.tar.gz", tag, goos, goarch),
		fmt.Sprintf("agent-hud-%s-%s", goos, goarch)
}

func validateUpdateArgs(req port.UpdateRequest) error {
	if req.Background && req.Force {
		return errors.New("--background and --force cannot be combined")
	}
	if req.Background && req.Check {
		return errors.New("--background and --check cannot be combined")
	}
	if req.HostID != "" {
		h := strings.ToLower(strings.TrimSpace(req.HostID))
		if h != "claude" && h != "agy" && h != "pi" && h != "codex" {
			return fmt.Errorf("invalid --host %q (expected claude, agy, pi, or codex)", req.HostID)
		}
	}
	if req.PostApply {
		if req.Check || req.Force || req.Background || req.Offline {
			return errors.New("--post-apply cannot be combined with --check, --force, --background, or --offline")
		}
		if _, ok := semver.Parse(req.ExpectedVersion); !ok {
			return fmt.Errorf("--post-apply requires valid SemVer --expected-version (got %q)", req.ExpectedVersion)
		}
		if !isValidHex64(req.ExpectedSHA256) {
			return errors.New("--post-apply requires valid lowercase 64-hex --expected-sha256")
		}
		return nil
	}
	if req.ExpectedVersion != "" || req.ExpectedSHA256 != "" || req.FromVersion != "" {
		return errors.New("--from-version, --expected-version, and --expected-sha256 require --post-apply")
	}
	return nil
}

// Update executes the frozen Rules 0-6 decision table and Stage 1 -> Stage 2 -> Stage 3 self-update flow.
func (s *UpdateService) Update(ctx context.Context, req port.UpdateRequest) (port.UpdateReport, int, error) {
	if err := validateUpdateArgs(req); err != nil {
		rep := port.UpdateReport{
			OK:               false,
			Action:           "failed",
			ErrorCode:        "invalid_args",
			Error:            err.Error(),
			CurrentVersion:   s.version,
			PostApplyActions: []port.PostApplyAction{},
		}
		return RedactUpdateReport(rep), 2, err
	}

	// Rule 0: --post-apply runs strictly offline with zero network, ignoring AGENT_HUD_OFFLINE=1!
	if req.PostApply {
		return s.runPostApply(ctx, req)
	}

	// Rule 1: Load config & compute fail-closed EffectiveNetworkPolicy.
	var prof config.Profile
	var loadErr error
	if s.cfgStore != nil {
		prof, _, loadErr = s.cfgStore.LoadEffective(req.CWD, strings.TrimSpace(req.ConfigPath))
	} else {
		prof = config.Profile{}
	}
	hostID := strings.ToLower(strings.TrimSpace(req.HostID))
	pol := config.ResolveEffectiveNetworkPolicy(prof, config.Profile{}, hostID, req.Env, req.Offline, loadErr)
	intervalHours := prof.UpdateCheckIntervalHoursValue()
	intervalSec := int64(intervalHours) * 3600

	baseReport := func() port.UpdateReport {
		return port.UpdateReport{
			Mode:             pol.UpdateMode,
			CurrentVersion:   s.version,
			PostApplyActions: []port.PostApplyAction{},
		}
	}

	if pol.Offline {
		rep := baseReport()
		rep.OK = true
		rep.Offline = true
		rep.Action = "skipped"
		rep.Reason = "offline"
		return RedactUpdateReport(rep), 0, nil
	}

	// Rule 5: Foreground --check bypasses update.mode and cooldown (refreshes update.json on success, never pollutes failureCount).
	if req.Check {
		return s.runForegroundCheck(ctx, baseReport(), intervalSec)
	}

	// Foreground mode="off" gate without --force (Rule 6).
	if !req.Background && pol.UpdateMode == "off" && !req.Force {
		rep := baseReport()
		rep.OK = true
		rep.Action = "skipped"
		rep.Reason = "disabled"
		return RedactUpdateReport(rep), 0, nil
	}

	if s.fetcher == nil || s.verifier == nil || s.binary == nil || s.stateStore == nil {
		err := errors.New("update service dependencies unavailable")
		rep := baseReport()
		rep.Action = "failed"
		rep.Reason = "unavailable"
		rep.Error = err.Error()
		return RedactUpdateReport(rep), 1, err
	}

	// Rule 2 & 3: Acquire Stage 1 0ms singleflight lock (L2 SH -> update.flock EX).
	unlockStage1, acquired, lockErr := s.stateStore.TryLock()
	if lockErr != nil {
		rep := baseReport()
		if errors.Is(lockErr, port.ErrUninstallInProgress) {
			rep.Action = "failed"
			rep.Reason = "uninstall_in_progress"
			if req.Background {
				return RedactUpdateReport(rep), 0, nil
			}
			rep.Error = lockErr.Error()
			return RedactUpdateReport(rep), 1, lockErr
		}
		rep.Action = "failed"
		rep.Reason = "lock_error"
		rep.Error = lockErr.Error()
		return RedactUpdateReport(rep), 1, lockErr
	}
	if !acquired {
		rep := baseReport()
		rep.OK = true
		rep.Action = "skipped"
		rep.Reason = "already_running"
		return RedactUpdateReport(rep), 0, nil
	}
	stage1Locked := true
	releaseStage1 := func() {
		if stage1Locked {
			stage1Locked = false
			unlockStage1()
		}
	}
	defer releaseStage1()

	nowUnix := s.nowFn().Unix()
	state, _, loadStateErr := s.stateStore.LoadStateChecked()
	if loadStateErr != nil {
		rep := baseReport()
		rep.Action = "failed"
		rep.Reason = "state_read_failed"
		rep.Error = loadStateErr.Error()
		return RedactUpdateReport(rep), 1, loadStateErr
	}
	state.SchemaVersion = 1
	state.CurrentVersion = s.version

	// Active pendingAttempt check (blocks concurrent duplicate downloads even during Stage 1->2 handoff!).
	if s.stateStore.IsPendingAttemptActive(state.PendingAttempt, nowUnix) {
		rep := baseReport()
		rep.OK = true
		rep.Action = "skipped"
		rep.Reason = "already_running"
		rep.NextAllowedUnix = state.NextAllowedUnix
		return RedactUpdateReport(rep), 0, nil
	}

	// Rule 4 (--background): re-evaluate EffectiveNetworkPolicy under update.flock.
	if req.Background {
		if s.cfgStore != nil {
			reProf, _, reErr := s.cfgStore.LoadEffective(req.CWD, strings.TrimSpace(req.ConfigPath))
			pol = config.ResolveEffectiveNetworkPolicy(reProf, config.Profile{}, hostID, req.Env, req.Offline, reErr)
			intervalHours = reProf.UpdateCheckIntervalHoursValue()
			intervalSec = int64(intervalHours) * 3600
		}
		if pol.Offline {
			rep := baseReport()
			rep.OK = true
			rep.Offline = true
			rep.Action = "skipped"
			rep.Reason = "offline"
			return RedactUpdateReport(rep), 0, nil
		}
		if pol.UpdateMode == "off" || !pol.UpdateCheck {
			// Rule 4.1: zero network, preserve lastCheckUnix/lastSuccessUnix/nextAllowedUnix/latestVersion;
			// update only lastAttemptUnix/lastAction/lastReason.
			state.LastAttemptUnix = nowUnix
			state.LastAction = "skipped"
			state.LastReason = "disabled"
			state.LastError = ""
			if saveErr := s.stateStore.SaveState(state); saveErr != nil {
				rep := baseReport()
				rep.Action = "failed"
				rep.Reason = "state_save_failed"
				rep.Error = saveErr.Error()
				return RedactUpdateReport(rep), 1, saveErr
			}
			rep := baseReport()
			rep.OK = true
			rep.Action = "skipped"
			rep.Reason = "disabled"
			rep.LatestVersion = state.LatestVersion
			rep.NextAllowedUnix = state.NextAllowedUnix
			return RedactUpdateReport(rep), 0, nil
		}
		if inCool, coolReason := IsUpdateInCooldown(state, nowUnix, intervalHours); inCool {
			rep := baseReport()
			rep.OK = true
			rep.Action = "skipped"
			rep.Reason = coolReason
			rep.LatestVersion = state.LatestVersion
			rep.NextAllowedUnix = state.NextAllowedUnix
			return RedactUpdateReport(rep), 0, nil
		}
	}

	// Rule 4.3: dev build & stable binary eligibility gate.
	recordBgIneligible := func(reason string) (port.UpdateReport, int, error) {
		state.LastAttemptUnix = nowUnix
		state.NextAllowedUnix = nowUnix + intervalSec
		state.FailureCount = 0
		state.LastAction = "skipped"
		state.LastReason = reason
		state.LastError = ""
		state.PendingAttempt = nil
		if saveErr := s.stateStore.SaveState(state); saveErr != nil {
			rep := baseReport()
			rep.Action = "failed"
			rep.Reason = "state_save_failed"
			rep.Error = saveErr.Error()
			return RedactUpdateReport(rep), 1, saveErr
		}
		rep := baseReport()
		rep.OK = true
		rep.Action = "skipped"
		rep.Reason = reason
		rep.NextAllowedUnix = state.NextAllowedUnix
		return RedactUpdateReport(rep), 0, nil
	}

	if _, validVer := semver.Parse(s.version); !validVer {
		if req.Background {
			return recordBgIneligible("dev_build")
		}
		err := fmt.Errorf("cannot self-update non-release version %q", s.version)
		rep := baseReport()
		rep.Action = "failed"
		rep.Reason = "dev_build"
		rep.Error = err.Error()
		return RedactUpdateReport(rep), 1, err
	}

	if eligReason, eligOK := s.binary.CheckUpdateEligibility(req.Env); !eligOK {
		if req.Background {
			return recordBgIneligible(eligReason)
		}
		err := fmt.Errorf("binary is not eligible for self-update: %s", eligReason)
		rep := baseReport()
		rep.Action = "failed"
		rep.Reason = eligReason
		rep.Error = err.Error()
		return RedactUpdateReport(rep), 1, err
	}

	// Rule 5: Stage 1 (120s total budget, immediate 150s in-flight lease with mirror-switch renewal).
	stage1Ctx, cancelStage1 := context.WithTimeout(ctx, stage1TotalBudget)
	defer cancelStage1()

	attemptID, err := randomHexN(8)
	if err != nil {
		rep := baseReport()
		rep.Action = "failed"
		rep.Reason = "internal_error"
		rep.Error = err.Error()
		return RedactUpdateReport(rep), 1, err
	}

	state.LastAttemptUnix = nowUnix
	state.NextAllowedUnix = nowUnix + inFlightLeaseSec
	state.LastAction = "in_progress"
	state.LastReason = ""
	state.LastError = ""
	state.PendingAttempt = &port.PendingUpdateAttempt{
		AttemptID:     attemptID,
		PID:           os.Getpid(),
		CreatedAtUnix: nowUnix,
	}
	if saveErr := s.stateStore.SaveState(state); saveErr != nil {
		rep := baseReport()
		rep.Action = "failed"
		rep.Reason = "state_save_failed"
		rep.Error = saveErr.Error()
		return RedactUpdateReport(rep), 1, saveErr
	}

	failStage1 := func(reason string, cause error, stagedPaths ...string) (port.UpdateReport, int, error) {
		for _, p := range stagedPaths {
			removeStageFileIfAllowed(s.stateStore.StageDir(), p)
		}
		failNow := s.nowFn().Unix()
		state.FailureCount++
		backoff := updateBackoffSec(state.FailureCount)
		state.LastAttemptUnix = failNow
		state.NextAllowedUnix = failNow + backoff
		state.LastAction = "failed"
		state.LastReason = reason
		state.LastError = cause.Error()
		state.PendingAttempt = nil
		retErr := cause
		if saveErr := s.stateStore.SaveState(state); saveErr != nil {
			retErr = errors.Join(cause, fmt.Errorf("save update state: %w", saveErr))
		}
		rep := baseReport()
		rep.Action = "failed"
		rep.Reason = reason
		rep.Error = retErr.Error()
		rep.NextAllowedUnix = state.NextAllowedUnix
		return RedactUpdateReport(rep), 1, retErr
	}

	tag, err := s.fetcher.ResolveLatestTag(stage1Ctx)
	if err != nil {
		return failStage1("resolve_failed", err)
	}
	latestVer := strings.TrimPrefix(tag, "v")
	cmp, cmpOK := semver.Compare(s.version, latestVer)
	if !cmpOK {
		return failStage1("invalid_version", fmt.Errorf("cannot compare %q and %q", s.version, latestVer))
	}
	if cmp >= 0 {
		okNow := s.nowFn().Unix()
		state.LastCheckUnix = okNow
		state.LastSuccessUnix = okNow
		state.NextAllowedUnix = okNow + intervalSec
		state.FailureCount = 0
		state.LatestVersion = latestVer
		state.LastAction = "up_to_date"
		state.LastReason = ""
		state.LastError = ""
		state.PendingAttempt = nil
		if saveErr := s.stateStore.SaveState(state); saveErr != nil {
			rep := baseReport()
			rep.Action = "failed"
			rep.Reason = "state_save_failed"
			rep.Error = saveErr.Error()
			return RedactUpdateReport(rep), 1, saveErr
		}
		rep := baseReport()
		rep.OK = true
		rep.Action = "up_to_date"
		rep.LatestVersion = latestVer
		rep.NextAllowedUnix = state.NextAllowedUnix
		return RedactUpdateReport(rep), 0, nil
	}

	// Background mode="notify": record available update and stop without downloading!
	if req.Background && !pol.UpdateAutoApply {
		okNow := s.nowFn().Unix()
		state.LastCheckUnix = okNow
		state.LastSuccessUnix = okNow
		state.NextAllowedUnix = okNow + intervalSec
		state.FailureCount = 0
		state.LatestVersion = latestVer
		state.LastAction = "update_available"
		state.LastReason = ""
		state.LastError = ""
		state.PendingAttempt = nil
		if saveErr := s.stateStore.SaveState(state); saveErr != nil {
			rep := baseReport()
			rep.Action = "failed"
			rep.Reason = "state_save_failed"
			rep.Error = saveErr.Error()
			return RedactUpdateReport(rep), 1, saveErr
		}
		rep := baseReport()
		rep.OK = true
		rep.Action = "update_available"
		rep.LatestVersion = latestVer
		rep.UpdateAvailable = true
		rep.NextAllowedUnix = state.NextAllowedUnix
		return RedactUpdateReport(rep), 0, nil
	}

	sums, err := s.fetcher.FetchChecksums(stage1Ctx, tag)
	if err != nil {
		return failStage1("checksums_failed", err)
	}
	goos := runtime.GOOS
	goarch := runtime.GOARCH
	arcAsset, rawBinAsset := releaseAssetNames(tag, goos, goarch)
	expectedArcSHA := strings.ToLower(strings.TrimSpace(sums[arcAsset]))
	expectedBinSHA := strings.ToLower(strings.TrimSpace(sums[rawBinAsset]))
	if !isValidHex64(expectedArcSHA) || !isValidHex64(expectedBinSHA) {
		return failStage1("checksum_missing", fmt.Errorf("official checksums.txt missing required digests for %s / %s", arcAsset, rawBinAsset))
	}

	r8, err := randomHexN(4)
	if err != nil {
		return failStage1("internal_error", err)
	}
	stagedArchivePath := filepath.Join(s.stateStore.StageDir(), fmt.Sprintf(".stage-%d-%d-%s.arc", os.Getpid(), nowUnix, r8))
	renewLease := func() error {
		tNow := s.nowFn().Unix()
		state.NextAllowedUnix = tNow + inFlightLeaseSec
		if state.PendingAttempt != nil {
			state.PendingAttempt.CreatedAtUnix = tNow
		}
		return s.stateStore.SaveState(state)
	}

	state.PendingAttempt.TargetVersion = latestVer
	state.PendingAttempt.StagedArchivePath = stagedArchivePath
	state.PendingAttempt.ExpectedBinSHA256 = expectedBinSHA
	if err := renewLease(); err != nil {
		return failStage1("state_save_failed", err)
	}

	mirrors, mirrorFirst := resolveMirrorsFromEnv(req.Env)
	var mirrorLeaseErr error
	dlSource, _, err := s.fetcher.DownloadArchive(stage1Ctx, port.ArchiveDownloadRequest{
		Tag:            tag,
		Version:        latestVer,
		GOOS:           goos,
		GOARCH:         goarch,
		AssetName:      arcAsset,
		ExpectedSHA256: expectedArcSHA,
		Mirrors:        mirrors,
		MirrorFirst:    mirrorFirst,
		DstPath:        stagedArchivePath,
		OnMirrorAttempt: func() error {
			if lErr := renewLease(); lErr != nil {
				mirrorLeaseErr = lErr
				return lErr
			}
			return nil
		},
	})
	if err != nil {
		reason := "download_failed"
		if mirrorLeaseErr != nil {
			reason = "state_save_failed"
		}
		return failStage1(reason, err, stagedArchivePath)
	}

	stagedBinPath, err := s.verifier.ExtractAndVerify(stage1Ctx, port.ArchiveVerifyRequest{
		ArchivePath:       stagedArchivePath,
		GOOS:              goos,
		ExpectedBinSHA256: expectedBinSHA,
		ExpectedVersion:   latestVer,
		StageDir:          s.stateStore.StageDir(),
	})
	if err != nil {
		return failStage1("verify_failed", err, stagedArchivePath)
	}

	state.PendingAttempt.StagedBinPath = stagedBinPath
	if err := renewLease(); err != nil {
		return failStage1("state_save_failed", err, stagedArchivePath, stagedBinPath)
	}

	// CRITICAL: Release Stage 1 locks BEFORE Stage 2 acquires all 5 locks strictly in two-tier ascending order!
	releaseStage1()

	// Rule 6: Stage 2 (5-lock atomic commit).
	var committedNextAllowed int64
	commitRes, commitErr := s.binary.CommitStagedBinary(ctx, port.BinaryCommitRequest{
		AttemptID:         attemptID,
		StagedArchivePath: stagedArchivePath,
		StagedPath:        stagedBinPath,
		ExpectedSHA256:    expectedBinSHA,
		TargetVersion:     latestVer,
		Env:               req.Env,
		AcquireUpdateLock: func() (func(), bool, error) {
			return s.stateStore.AcquireLockWithWait(ctx, stage2LockWait)
		},
		VerifyAttempt: func() (bool, error) {
			cur, ok, loadErr := s.stateStore.LoadStateChecked()
			if loadErr != nil {
				return false, loadErr
			}
			if !ok || cur.PendingAttempt == nil {
				return false, nil
			}
			att := cur.PendingAttempt
			if att.AttemptID != attemptID || att.StagedBinPath != stagedBinPath || att.StagedArchivePath != stagedArchivePath {
				return false, nil
			}
			return true, nil
		},
		OnCommitted: func() error {
			cNow := s.nowFn().Unix()
			committedNextAllowed = cNow + intervalSec
			cur, _, loadErr := s.stateStore.LoadStateChecked()
			if loadErr != nil {
				return fmt.Errorf("read update state after commit: %w", loadErr)
			}
			cur.SchemaVersion = 1
			cur.LastCheckUnix = cNow
			cur.LastAttemptUnix = cNow
			cur.LastSuccessUnix = cNow
			cur.NextAllowedUnix = committedNextAllowed
			cur.FailureCount = 0
			cur.CurrentVersion = latestVer
			cur.LatestVersion = latestVer
			cur.LastInstalledVersion = latestVer
			cur.LastAction = "updated"
			cur.LastReason = ""
			cur.LastError = ""
			cur.PendingAttempt = nil
			return s.stateStore.SaveState(cur)
		},
	})

	if commitRes.Action != "updated" {
		// Early-failure cleanup contract using an independent bounded 2s context!
		s.cleanupEarlyStage2Failure(attemptID, stagedArchivePath, stagedBinPath, latestVer, intervalSec, commitRes, commitErr)

		rep := baseReport()
		rep.LatestVersion = latestVer
		rep.PreviousVersion = commitRes.PreviousVersion
		rep.BinaryPath = commitRes.StablePath
		rep.Action = commitRes.Action
		if rep.Action == "" {
			rep.Action = "failed"
		}
		rep.Reason = commitRes.Reason
		if commitErr != nil {
			rep.Error = commitErr.Error()
		}
		if stAfter, ok := s.stateStore.LoadState(); ok {
			rep.NextAllowedUnix = stAfter.NextAllowedUnix
		}
		if rep.Action == "up_to_date" || rep.Action == "skipped" {
			rep.OK = true
			return RedactUpdateReport(rep), 0, nil
		}
		if req.Background && errors.Is(commitErr, port.ErrUninstallInProgress) {
			rep.Action = "failed"
			rep.Reason = "uninstall_in_progress"
			return RedactUpdateReport(rep), 0, nil
		}
		return RedactUpdateReport(rep), 1, commitErr
	}

	// Stage 3: All locks released -> invoke newly installed binary's bounded 10s --post-apply reconciliation!
	var postActions []port.PostApplyAction
	var postWarnings []string
	var postCommitWarnings []string
	if commitRes.CleanupErr != nil {
		w := "stage_cleanup: " + commitRes.CleanupErr.Error()
		postWarnings = append(postWarnings, w)
		postCommitWarnings = append(postCommitWarnings, w)
	}
	if commitRes.StateSaveErr != nil {
		w := "state_save: " + commitRes.StateSaveErr.Error()
		postWarnings = append(postWarnings, w)
		postCommitWarnings = append(postCommitWarnings, w)
	}
	if s.postApply != nil {
		paCtx, paCancel := context.WithTimeout(ctx, postApplyStageTimeout)
		pa, paErr := s.postApply.RunPostApply(paCtx, port.PostApplyRunRequest{
			BinaryPath:      commitRes.StablePath,
			FromVersion:     commitRes.PreviousVersion,
			ExpectedVersion: latestVer,
			ExpectedSHA256:  commitRes.CommittedSHA256,
			Env:             req.Env,
		})
		paCancel()
		postActions = append(postActions, pa...)
		for _, a := range pa {
			if a.Status == "failed" {
				postWarnings = append(postWarnings, fmt.Sprintf("%s: %s", a.ID, a.Message))
			}
		}
		if paErr != nil {
			postActions = append(postActions, port.PostApplyAction{
				ID:      "post_apply.exec",
				Target:  commitRes.StablePath,
				Status:  "failed",
				Message: paErr.Error(),
			})
			postWarnings = append(postWarnings, "post_apply.exec: "+paErr.Error())
		}
	}
	if len(postWarnings) > 0 && s.stateStore != nil {
		if wErr := s.persistPostApplyWarnings(postWarnings); wErr != nil {
			postCommitWarnings = append(postCommitWarnings, "post_apply_warnings_save: "+wErr.Error())
		}
	}

	rep := baseReport()
	rep.OK = true
	rep.Action = "updated"
	rep.CurrentVersion = latestVer
	rep.PreviousVersion = commitRes.PreviousVersion
	rep.LatestVersion = latestVer
	rep.BinaryPath = commitRes.StablePath
	rep.DownloadSource = dlSource
	rep.NextAllowedUnix = committedNextAllowed
	rep.PostApplyActions = postActions
	rep.PostCommitWarnings = postCommitWarnings
	return RedactUpdateReport(rep), 0, nil
}

func (s *UpdateService) persistPostApplyWarnings(warnings []string) error {
	warnCtx, cancel := context.WithTimeout(context.Background(), earlyCleanupTimeout)
	defer cancel()
	unlock, acq, err := s.stateStore.AcquireLockWithWait(warnCtx, earlyCleanupTimeout)
	if err != nil {
		return err
	}
	if !acq || unlock == nil {
		return errors.New("update lock busy while persisting post-apply warnings")
	}
	defer unlock()
	cur, ok, loadErr := s.stateStore.LoadStateChecked()
	if loadErr != nil {
		return loadErr
	}
	if !ok {
		cur = port.UpdateState{SchemaVersion: 1, CurrentVersion: s.version}
	}
	cur.PostApplyWarnings = redactStringSliceText(warnings)
	return s.stateStore.SaveState(cur)
}

func (s *UpdateService) cleanupEarlyStage2Failure(
	attemptID, stagedArchivePath, stagedBinPath, latestVer string,
	intervalSec int64,
	commitRes port.BinaryCommitResult,
	commitErr error,
) {
	cleanupCtx, cancel := context.WithTimeout(context.Background(), earlyCleanupTimeout)
	defer cancel()

	var (
		unlock func()
		acq    bool
		err    error
	)
	if errors.Is(commitErr, port.ErrUninstallInProgress) {
		// 0ms non-blocking probe: immediately yields if L2 EX is held (--purge-cache/--purge-binary)!
		unlock, acq, err = s.stateStore.TryLock()
	} else {
		unlock, acq, err = s.stateStore.AcquireLockWithWait(cleanupCtx, earlyCleanupTimeout)
	}
	if err != nil || !acq || unlock == nil {
		// Defer safely to LockDead + SweepOrphans/next update without touching update-stage/ unlocked!
		return
	}
	defer unlock()

	cur, ok, loadErr := s.stateStore.LoadStateChecked()
	if loadErr != nil || !ok || cur.PendingAttempt == nil || cur.PendingAttempt.AttemptID != attemptID {
		// Corrupt state or newer attempt superseded our pendingAttempt -> do NOT overwrite state or touch staged files!
		return
	}

	removeStageFileIfAllowed(s.stateStore.StageDir(), stagedArchivePath)
	removeStageFileIfAllowed(s.stateStore.StageDir(), stagedBinPath)

	cNow := s.nowFn().Unix()
	cur.PendingAttempt = nil
	if commitRes.Action == "up_to_date" {
		cur.LastCheckUnix = cNow
		cur.LastSuccessUnix = cNow
		cur.NextAllowedUnix = cNow + intervalSec
		cur.FailureCount = 0
		cur.LatestVersion = latestVer
		cur.LastAction = "up_to_date"
		cur.LastReason = commitRes.Reason
		cur.LastError = ""
	} else {
		cur.FailureCount++
		cur.LastAttemptUnix = cNow
		cur.NextAllowedUnix = cNow + updateBackoffSec(cur.FailureCount)
		cur.LastAction = "failed"
		cur.LastReason = commitRes.Reason
		if commitErr != nil {
			cur.LastError = commitErr.Error()
		}
	}
	_ = s.stateStore.SaveState(cur)
}

func removeStageFileIfAllowed(stageDir, targetPath string) {
	if strings.TrimSpace(stageDir) == "" || strings.TrimSpace(targetPath) == "" {
		return
	}
	base := filepath.Base(targetPath)
	if !reStageFileName.MatchString(base) {
		return
	}
	if filepath.Clean(filepath.Dir(targetPath)) != filepath.Clean(stageDir) {
		return
	}
	fi, err := os.Lstat(targetPath)
	if err != nil || fi.Mode()&os.ModeSymlink != 0 || !fi.Mode().IsRegular() {
		return
	}
	_ = os.Remove(targetPath)
}

func (s *UpdateService) runForegroundCheck(ctx context.Context, rep port.UpdateReport, intervalSec int64) (port.UpdateReport, int, error) {
	if s.fetcher == nil {
		err := errors.New("release fetcher unavailable")
		rep.Action = "failed"
		rep.Reason = "unavailable"
		rep.Error = err.Error()
		return RedactUpdateReport(rep), 1, err
	}
	tag, err := s.fetcher.ResolveLatestTag(ctx)
	if err != nil {
		// Rule 5: failure does NOT increment failureCount or pollute background backoff window.
		rep.Action = "failed"
		rep.Reason = "resolve_failed"
		rep.Error = err.Error()
		return RedactUpdateReport(rep), 1, err
	}
	latestVer := strings.TrimPrefix(tag, "v")
	rep.LatestVersion = latestVer

	nowUnix := s.nowFn().Unix()
	nextAllowed := nowUnix + intervalSec
	var action, reason string
	cmp, ok := semver.Compare(s.version, latestVer)
	switch {
	case !ok:
		rep.OK = true
		action = "skipped"
		reason = "dev_build"
	case cmp < 0:
		rep.OK = true
		action = "update_available"
		rep.UpdateAvailable = true
	default:
		rep.OK = true
		action = "up_to_date"
		rep.UpdateAvailable = false
	}
	rep.Action = action
	rep.Reason = reason
	rep.NextAllowedUnix = nextAllowed

	// Rule 5: on success, refresh update.json (latestVersion, timestamps, nextAllowedUnix, failureCount=0).
	if s.stateStore != nil {
		saveCtx, cancel := context.WithTimeout(ctx, stage2LockWait)
		unlock, acq, lockErr := s.stateStore.AcquireLockWithWait(saveCtx, stage2LockWait)
		cancel()
		if errors.Is(lockErr, port.ErrUninstallInProgress) {
			rep.OK = false
			rep.Action = "failed"
			rep.Reason = "uninstall_in_progress"
			rep.Error = lockErr.Error()
			return RedactUpdateReport(rep), 1, lockErr
		}
		if lockErr != nil {
			rep.OK = false
			rep.Action = "failed"
			rep.Reason = "lock_error"
			rep.Error = lockErr.Error()
			return RedactUpdateReport(rep), 1, lockErr
		}
		if acq && unlock != nil {
			defer unlock()
			cur, _, loadErr := s.stateStore.LoadStateChecked()
			if loadErr != nil {
				rep.OK = false
				rep.Action = "failed"
				rep.Reason = "state_read_failed"
				rep.Error = loadErr.Error()
				return RedactUpdateReport(rep), 1, loadErr
			}
			cur.SchemaVersion = 1
			cur.CurrentVersion = s.version
			cur.LatestVersion = latestVer
			cur.LastCheckUnix = nowUnix
			cur.LastAttemptUnix = nowUnix
			cur.LastSuccessUnix = nowUnix
			cur.NextAllowedUnix = nextAllowed
			cur.FailureCount = 0
			cur.LastAction = action
			cur.LastReason = reason
			cur.LastError = ""
			if saveErr := s.stateStore.SaveState(cur); saveErr != nil {
				rep.OK = false
				rep.Action = "failed"
				rep.Reason = "state_save_failed"
				rep.Error = saveErr.Error()
				return RedactUpdateReport(rep), 1, saveErr
			}
		}
	}
	return RedactUpdateReport(rep), 0, nil
}

func (s *UpdateService) runPostApply(ctx context.Context, req port.UpdateRequest) (port.UpdateReport, int, error) {
	expected := port.ExpectedBinaryIdentity{
		Version: strings.TrimPrefix(strings.TrimSpace(req.ExpectedVersion), "v"),
		SHA256:  req.ExpectedSHA256,
	}
	rep := port.UpdateReport{
		OK:               true,
		Offline:          true,
		Action:           "post_applied",
		CurrentVersion:   expected.Version,
		PreviousVersion:  req.FromVersion,
		LatestVersion:    expected.Version,
		PostApplyActions: []port.PostApplyAction{},
	}

	failUninstall := func(err error) (port.UpdateReport, int, error) {
		rep.OK = false
		rep.Action = "failed"
		rep.Reason = "uninstall_in_progress"
		rep.Error = err.Error()
		return RedactUpdateReport(rep), 1, err
	}

	// Step 1: Cleanup stale Windows .old binaries.
	if s.binary != nil {
		removed, err := s.binary.CleanupStaleOldBinaries(req.Env)
		if errors.Is(err, port.ErrUninstallInProgress) {
			return failUninstall(err)
		}
		act := port.PostApplyAction{ID: "windows.old_cleanup"}
		switch {
		case err != nil:
			act.Status = "failed"
			act.Message = err.Error()
		case len(removed) > 0:
			act.Status = "fixed"
			act.Message = fmt.Sprintf("removed %d stale backup(s)", len(removed))
		default:
			act.Status = "skipped"
		}
		rep.PostApplyActions = append(rep.PostApplyActions, act)
	}

	superseded := false

	// Step 2: Repair managed symlink if registered and still matching expected stable binary identity.
	if s.pathCfg != nil {
		pRep, pErr := s.pathCfg.RepairManagedSymlinkForUpdate(ctx, req.Env, expected)
		if errors.Is(pErr, port.ErrUninstallInProgress) || pRep.Reason == "uninstall_in_progress" {
			if pErr == nil {
				pErr = port.ErrUninstallInProgress
			}
			return failUninstall(pErr)
		}
		act := port.PostApplyAction{ID: "path.symlink", Target: pRep.SymlinkPath}
		switch {
		case pRep.Reason == "superseded":
			act.Status = "skipped"
			act.Message = "superseded"
			superseded = true
		case pErr != nil || pRep.Action == "failed":
			act.Status = "failed"
			detail := pRep.Error
			if detail == "" && pErr != nil {
				detail = pErr.Error()
			}
			if pRep.Reason != "" {
				if detail != "" && !strings.HasPrefix(detail, pRep.Reason+":") {
					act.Message = pRep.Reason + ": " + detail
				} else if detail != "" {
					act.Message = detail
				} else {
					act.Message = pRep.Reason
				}
			} else {
				act.Message = detail
			}
		case pRep.Action == "installed" || pRep.Action == "repaired" || pRep.SymlinkAction == "created" || pRep.SymlinkAction == "repaired":
			act.Status = "fixed"
			act.Message = pRep.SymlinkAction
		default:
			act.Status = "skipped"
			if pRep.Reason != "" {
				act.Message = pRep.Reason
			} else if pRep.Action == "up_to_date" {
				act.Message = "up_to_date"
			}
		}
		rep.PostApplyActions = append(rep.PostApplyActions, act)
	}

	if superseded {
		rep.Action = "skipped"
		rep.Reason = "superseded"
		return RedactUpdateReport(rep), 0, nil
	}

	// Step 3: Refresh already-installed managed Pi package under generation-checked write locks.
	if s.assets != nil {
		piAct, piErr := s.assets.EnsureManagedPiPackageForUpdate(expected)
		if errors.Is(piErr, port.ErrUninstallInProgress) {
			return failUninstall(piErr)
		}
		if piErr != nil && piAct.Status == "" {
			piAct = port.PostApplyAction{ID: "pi.package", Status: "failed", Message: piErr.Error()}
		}
		rep.PostApplyActions = append(rep.PostApplyActions, piAct)
		if piAct.Message == "superseded" {
			rep.Action = "skipped"
			rep.Reason = "superseded"
			return RedactUpdateReport(rep), 0, nil
		}

		// Step 4: Refresh already-installed managed host skills (claude, agy, codex).
		for _, h := range []string{"claude", "agy", "codex"} {
			skAct, skErr := s.assets.EnsureManagedSkillForUpdate(h, expected)
			if errors.Is(skErr, port.ErrUninstallInProgress) {
				return failUninstall(skErr)
			}
			if skErr != nil && skAct.Status == "" {
				skAct = port.PostApplyAction{ID: "host." + h + ".skill", Status: "failed", Message: skErr.Error()}
			}
			rep.PostApplyActions = append(rep.PostApplyActions, skAct)
			if skAct.Message == "superseded" {
				rep.Action = "skipped"
				rep.Reason = "superseded"
				return RedactUpdateReport(rep), 0, nil
			}
		}
	}

	// Step 5: Recycle outdated companion daemon (preserves newer daemon versions like 2.1.0!).
	if s.daemonCtrl != nil {
		dRes, dErr := s.daemonCtrl.ShutdownIfOutdated(ctx, expected.Version)
		if errors.Is(dErr, port.ErrUninstallInProgress) || dRes.Reason == "uninstall_in_progress" {
			if dErr == nil {
				dErr = port.ErrUninstallInProgress
			}
			return failUninstall(dErr)
		}
		act := port.PostApplyAction{ID: "daemon.recycle"}
		switch {
		case dErr != nil:
			act.Status = "failed"
			act.Message = dErr.Error()
		case dRes.Action == "failed":
			act.Status = "failed"
			switch {
			case dRes.Reason != "" && dRes.Message != "":
				if strings.HasPrefix(dRes.Message, dRes.Reason+":") {
					act.Message = dRes.Message
				} else {
					act.Message = dRes.Reason + ": " + dRes.Message
				}
			case dRes.Message != "":
				act.Message = dRes.Message
			case dRes.Reason != "":
				act.Message = dRes.Reason
			default:
				act.Message = "daemon recycle failed"
			}
		case dRes.Action == "shutdown" || dRes.Action == "removed_stale_socket":
			act.Status = "fixed"
			act.Message = dRes.Action
		default:
			act.Status = "skipped"
			if dRes.Reason != "" {
				act.Message = dRes.Reason
			} else {
				act.Message = dRes.Action
			}
		}
		rep.PostApplyActions = append(rep.PostApplyActions, act)
	}

	return RedactUpdateReport(rep), 0, nil
}
