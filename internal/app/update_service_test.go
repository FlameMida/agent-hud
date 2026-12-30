package app_test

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
	"sync"
	"sync/atomic"
	"testing"
	"time"

	agenthud "github.com/FlameMida/agent-hud"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/paths"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/settings"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/update"
	"github.com/FlameMida/agent-hud/internal/app"
	"github.com/FlameMida/agent-hud/internal/domain/config"
	"github.com/FlameMida/agent-hud/internal/port"
)

type fakeUpdateConfigStore struct {
	global    config.Profile
	workspace config.Profile
	loadErr   error
}

func (f *fakeUpdateConfigStore) LoadEffective(string, string) (config.Profile, []config.SecurityWarning, error) {
	p, warns := config.MergeWorkspaceOverlay(f.global, f.workspace, false)
	return p, warns, f.loadErr
}
func (f *fakeUpdateConfigStore) Set(bool, string, map[string]string) error { return nil }
func (f *fakeUpdateConfigStore) Unset(bool, string, []string) error        { return nil }
func (f *fakeUpdateConfigStore) Undo(bool, string) error                   { return nil }
func (f *fakeUpdateConfigStore) Reset(bool, string) error                  { return nil }
func (f *fakeUpdateConfigStore) SchemaJSON() []byte                        { return nil }
func (f *fakeUpdateConfigStore) LoadEditable(bool, string) (port.EditableConfig, error) {
	return port.EditableConfig{}, nil
}
func (f *fakeUpdateConfigStore) SaveDraft(bool, string, config.Profile, config.Profile, string, bool) (string, error) {
	return "", nil
}

type fakeReleaseFetcher struct {
	latestTag     string
	latestErr     error
	checksums     map[string]string
	checksumsErr  error
	downloadFn    func(ctx context.Context, req port.ArchiveDownloadRequest) (string, string, error)
	resolveCalls  atomic.Int32
	checksumCalls atomic.Int32
	downloadCalls atomic.Int32
}

func (f *fakeReleaseFetcher) ResolveLatestTag(ctx context.Context) (string, error) {
	f.resolveCalls.Add(1)
	if f.latestErr != nil {
		return "", f.latestErr
	}
	return f.latestTag, nil
}
func (f *fakeReleaseFetcher) FetchChecksums(ctx context.Context, tag string) (map[string]string, error) {
	f.checksumCalls.Add(1)
	if f.checksumsErr != nil {
		return nil, f.checksumsErr
	}
	return f.checksums, nil
}
func (f *fakeReleaseFetcher) DownloadArchive(ctx context.Context, req port.ArchiveDownloadRequest) (string, string, error) {
	f.downloadCalls.Add(1)
	if f.downloadFn != nil {
		return f.downloadFn(ctx, req)
	}
	if req.OnMirrorAttempt != nil {
		if err := req.OnMirrorAttempt(); err != nil {
			return "", "", err
		}
	}
	_ = os.MkdirAll(filepath.Dir(req.DstPath), 0o700)
	_ = os.WriteFile(req.DstPath, []byte("arc"), 0o600)
	return "official", req.ExpectedSHA256, nil
}

type fakeArchiveVerifier struct {
	extractFn func(ctx context.Context, req port.ArchiveVerifyRequest) (string, error)
}

func (f *fakeArchiveVerifier) ExtractAndVerify(ctx context.Context, req port.ArchiveVerifyRequest) (string, error) {
	if f.extractFn != nil {
		return f.extractFn(ctx, req)
	}
	_ = os.MkdirAll(req.StageDir, 0o700)
	ext := ".bin"
	if req.GOOS == "windows" {
		ext = ".exe"
	}
	p := filepath.Join(req.StageDir, fmt.Sprintf(".stage-%d-1700000000-bbbbbbbb%s", os.Getpid(), ext))
	_ = os.WriteFile(p, []byte("new-bin-2.0.3"), 0o700)
	return p, nil
}

type fakePostApplyRunner struct {
	calls   atomic.Int32
	lastReq port.PostApplyRunRequest
	actions []port.PostApplyAction
	err     error
}

func (f *fakePostApplyRunner) RunPostApply(ctx context.Context, req port.PostApplyRunRequest) ([]port.PostApplyAction, error) {
	f.calls.Add(1)
	f.lastReq = req
	return f.actions, f.err
}

type fakeDaemonCtrlForUpdate struct {
	shutdownRes port.DaemonShutdownResult
	shutdownErr error
	calls       atomic.Int32
}

func (f *fakeDaemonCtrlForUpdate) Inspect(context.Context) port.DaemonCheck {
	return port.DaemonCheck{}
}
func (f *fakeDaemonCtrlForUpdate) ShutdownIfOutdated(ctx context.Context, expectedVersion string) (port.DaemonShutdownResult, error) {
	f.calls.Add(1)
	return f.shutdownRes, f.shutdownErr
}

type fakeBinaryInstallerForUpdate struct {
	eligReason string
	eligOK     bool
	commitFn   func(ctx context.Context, req port.BinaryCommitRequest) (port.BinaryCommitResult, error)
	cleanedOld []string
}

func (f *fakeBinaryInstallerForUpdate) InspectBinary(string, map[string]string) port.BinaryStatus {
	return port.BinaryStatus{}
}
func (f *fakeBinaryInstallerForUpdate) InstallToStable(context.Context, string, map[string]string) (port.BinaryInstallResult, error) {
	return port.BinaryInstallResult{}, nil
}
func (f *fakeBinaryInstallerForUpdate) AcquireDataSharedLock(map[string]string) (func(), error) {
	return func() {}, nil
}
func (f *fakeBinaryInstallerForUpdate) CleanupStaleOldBinaries(map[string]string) ([]string, error) {
	return f.cleanedOld, nil
}
func (f *fakeBinaryInstallerForUpdate) CheckUpdateEligibility(map[string]string) (string, bool) {
	return f.eligReason, f.eligOK
}
func (f *fakeBinaryInstallerForUpdate) CommitStagedBinary(ctx context.Context, req port.BinaryCommitRequest) (port.BinaryCommitResult, error) {
	if f.commitFn != nil {
		return f.commitFn(ctx, req)
	}
	u, acq, err := req.AcquireUpdateLock()
	if err != nil {
		return port.BinaryCommitResult{Action: "failed", Reason: "lock_error"}, err
	}
	if !acq {
		return port.BinaryCommitResult{Action: "failed", Reason: "lock_busy"}, errors.New("lock busy")
	}
	defer u()
	ok, err := req.VerifyAttempt()
	if err != nil {
		return port.BinaryCommitResult{Action: "failed", Reason: "verify_attempt_failed"}, err
	}
	if !ok {
		return port.BinaryCommitResult{Action: "skipped", Reason: "attempt_superseded"}, nil
	}
	_ = os.Remove(req.StagedArchivePath)
	_ = os.Remove(req.StagedPath)
	var saveErr error
	if req.OnCommitted != nil {
		saveErr = req.OnCommitted()
	}
	return port.BinaryCommitResult{
		Action:          "updated",
		PreviousVersion: "2.0.2",
		StablePath:      "/tmp/agent-hud",
		CommittedSHA256: req.ExpectedSHA256,
		StateSaveErr:    saveErr,
	}, nil
}

func shaHexOf(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func defaultTestChecksums(ver, binSHA string) map[string]string {
	ext := ".tar.gz"
	binExt := ""
	if runtime.GOOS == "windows" {
		ext = ".zip"
		binExt = ".exe"
	}
	return map[string]string{
		fmt.Sprintf("agent-hud-v%s-%s-%s%s", ver, runtime.GOOS, runtime.GOARCH, ext): shaHexOf("arc"),
		fmt.Sprintf("agent-hud-%s-%s%s", runtime.GOOS, runtime.GOARCH, binExt):       binSHA,
	}
}

func TestUpdateService_DecisionTableLeaseRenewalAndLockedSupersededPostApply(t *testing.T) {
	ctx := context.Background()
	binSHA := shaHexOf("new-bin-2.0.3")

	newHarness := func(t *testing.T, ver string, globalCfg config.Profile) (*app.UpdateService, *update.StateStore, *fakeReleaseFetcher, *fakeArchiveVerifier, *fakePostApplyRunner, *fakeBinaryInstallerForUpdate, *int64) {
		t.Helper()
		now := int64(1700001000)
		cacheDir := t.TempDir()
		stStore := update.NewStateStore(cacheDir)
		cfgStore := &fakeUpdateConfigStore{global: globalCfg}
		fetcher := &fakeReleaseFetcher{
			latestTag: "v2.0.3",
			checksums: defaultTestChecksums("2.0.3", binSHA),
		}
		verifier := &fakeArchiveVerifier{}
		paRunner := &fakePostApplyRunner{actions: []port.PostApplyAction{{ID: "daemon.recycle", Status: "skipped"}}}
		binInst := &fakeBinaryInstallerForUpdate{eligOK: true}
		svc := app.NewUpdateService(ver, cfgStore, fetcher, verifier, binInst, stStore, paRunner, nil, nil, nil, func() time.Time { return time.Unix(now, 0) })
		return svc, stStore, fetcher, verifier, paRunner, binInst, &now
	}

	// 1. Mode decisions: notify foreground applies; off foreground skips (0) & --force applies (0);
	//    cooldown bg skips (0) & fg --check bypasses cooldown without polluting failureCount;
	//    notify bg failure writes backoff; hostOverrides.claude.behavior.offline skips offline zero net;
	//    dev fg --check returns ok=true, skipped/dev_build + latestVersion.
	t.Run("decision_table_modes_cooldown_backoff_host_offline_and_dev", func(t *testing.T) {
		// mode="notify" foreground applies directly!
		notifyCfg := config.Profile{}
		notifyCfg.Update.Mode = "notify"
		svc, stStore, fetcher, _, _, _, now := newHarness(t, "2.0.2", notifyCfg)
		rep, code, err := svc.Update(ctx, port.UpdateRequest{})
		if err != nil || code != 0 || rep.Action != "updated" || rep.LatestVersion != "2.0.3" {
			t.Fatalf("notify fg apply = (%+v, %d, %v), want updated/0", rep, code, err)
		}

		// mode="off" foreground skips (disabled, 0), --force upgrades (0)!
		offCfg := config.Profile{}
		offCfg.Update.Mode = "off"
		svcOff, _, _, _, _, _, _ := newHarness(t, "2.0.2", offCfg)
		repOff, codeOff, _ := svcOff.Update(ctx, port.UpdateRequest{})
		if codeOff != 0 || repOff.Action != "skipped" || repOff.Reason != "disabled" {
			t.Fatalf("off fg = (%+v, %d), want skipped/disabled/0", repOff, codeOff)
		}
		repForce, codeForce, err := svcOff.Update(ctx, port.UpdateRequest{Force: true})
		if err != nil || codeForce != 0 || repForce.Action != "updated" {
			t.Fatalf("off fg --force = (%+v, %d, %v), want updated/0", repForce, codeForce, err)
		}

		// Cooldown: --background skips zero net; foreground --check bypasses cooldown AND failure does NOT pollute failureCount!
		_ = stStore.SaveState(port.UpdateState{
			SchemaVersion: 1, LastCheckUnix: *now - 60, NextAllowedUnix: *now + 3600, FailureCount: 0,
		})
		beforeResolve := fetcher.resolveCalls.Load()
		repCool, codeCool, _ := svc.Update(ctx, port.UpdateRequest{Background: true})
		if codeCool != 0 || repCool.Action != "skipped" || fetcher.resolveCalls.Load() != beforeResolve {
			t.Fatalf("cooldown bg = (%+v, %d) resolveDelta=%d", repCool, codeCool, fetcher.resolveCalls.Load()-beforeResolve)
		}
		fetcher.latestErr = errors.New("network boom")
		_, codeChk, _ := svc.Update(ctx, port.UpdateRequest{Check: true})
		if codeChk != 1 {
			t.Fatalf("fg --check network err expected exit 1, got %d", codeChk)
		}
		if stAfter, ok := stStore.LoadState(); !ok || stAfter.FailureCount != 0 {
			t.Fatalf("fg --check failure polluted failureCount: %+v", stAfter)
		}

		// notify background failure writes backoff ladder [300, 900, 3600, 14400]!
		svcN, stN, fN, _, _, _, nowN := newHarness(t, "2.0.2", notifyCfg)
		fN.latestErr = errors.New("unreachable")
		wantBackoffs := []int64{300, 900, 3600, 14400, 14400}
		for i, wantB := range wantBackoffs {
			*nowN += 20000
			_, c, _ := svcN.Update(ctx, port.UpdateRequest{Background: true})
			if c != 1 {
				t.Fatalf("notify bg fail #%d expected exit 1, got %d", i+1, c)
			}
			st, _ := stN.LoadState()
			if st.FailureCount != i+1 || st.NextAllowedUnix != *nowN+wantB {
				t.Fatalf("fail #%d state = (fc=%d next=%d), want (fc=%d next=%d)", i+1, st.FailureCount, st.NextAllowedUnix, i+1, *nowN+wantB)
			}
		}

		// hostOverrides.claude.behavior.offline = true -> --background --host claude zero net skipped (offline) exit 0!
		hostOffCfg := config.Profile{}
		tVal := true
		hostOffCfg.HostOverrides = map[string]*config.Profile{"claude": {Behavior: config.BehaviorSpec{Offline: &tVal}}}
		svcH, _, fH, _, _, _, _ := newHarness(t, "2.0.2", hostOffCfg)
		repH, codeH, _ := svcH.Update(ctx, port.UpdateRequest{Background: true, HostID: "claude"})
		if codeH != 0 || repH.Action != "skipped" || repH.Reason != "offline" || fH.resolveCalls.Load() != 0 {
			t.Fatalf("claude offline = (%+v, %d) calls=%d", repH, codeH, fH.resolveCalls.Load())
		}

		// dev foreground --check -> ok=true, skipped/dev_build, latestVersion=2.0.3, exit 0!
		svcDev, stDev, _, _, _, _, nowDev := newHarness(t, "dev", config.Profile{})
		repDev, codeDev, _ := svcDev.Update(ctx, port.UpdateRequest{Check: true})
		if codeDev != 0 || !repDev.OK || repDev.Action != "skipped" || repDev.Reason != "dev_build" || repDev.LatestVersion != "2.0.3" {
			t.Fatalf("dev fg --check = (%+v, %d)", repDev, codeDev)
		}
		if stChk, ok := stDev.LoadState(); !ok || stChk.LatestVersion != "2.0.3" || stChk.LastCheckUnix != *nowDev {
			t.Fatalf("dev fg --check did not refresh update.json: %+v", stChk)
		}
		// dev --background (fresh state) writes LastAttemptUnix + NextAllowedUnix preserving LastCheckUnix==0!
		svcDevBg, stDevBg, _, _, _, _, nowDevBg := newHarness(t, "dev", config.Profile{})
		repDevBg, codeDevBg, _ := svcDevBg.Update(ctx, port.UpdateRequest{Background: true})
		if codeDevBg != 0 || repDevBg.Action != "skipped" || repDevBg.Reason != "dev_build" {
			t.Fatalf("dev bg = (%+v, %d)", repDevBg, codeDevBg)
		}
		stD, ok := stDevBg.LoadState()
		if !ok || stD.LastCheckUnix != 0 || stD.LastAttemptUnix != *nowDevBg || stD.NextAllowedUnix <= *nowDevBg {
			t.Fatalf("dev bg state = %+v, want LastCheckUnix==0 and NextAllowedUnix>now", stD)
		}
	})

	// 2. 150s lease renewal during >60s slow download + active pendingAttempt blocks Update B (already_running).
	t.Run("in_flight_150s_lease_renewal_and_pending_attempt_singleflight", func(t *testing.T) {
		svc, stStore, fetcher, _, _, _, now := newHarness(t, "2.0.2", config.Profile{})
		fetcher.downloadFn = func(ctx context.Context, req port.ArchiveDownloadRequest) (string, string, error) {
			// Simulate 70s elapsed (>60s) during slow first mirror -> lease still covers short processes!
			*now += 70
			stMid, ok := stStore.LoadState()
			if !ok {
				t.Fatalf("missing update.json during Stage 1")
			}
			if inCool, _ := app.IsUpdateInCooldown(stMid, *now, 24); !inCool {
				t.Fatalf("expected 150s in-flight lease to keep independent short process in cooldown at +70s")
			}
			// Renew lease before trying mirror 2
			if req.OnMirrorAttempt != nil {
				if err := req.OnMirrorAttempt(); err != nil {
					return "", "", err
				}
			}
			// Simulate another 100s elapsed (total 170s > initial 150s, but < renewed +150s!)
			*now += 100
			stRenewed, _ := stStore.LoadState()
			if inCool, _ := app.IsUpdateInCooldown(stRenewed, *now, 24); !inCool {
				t.Fatalf("expected renewed 150s lease to keep short process in cooldown at +100s after renewal")
			}
			_ = os.MkdirAll(filepath.Dir(req.DstPath), 0o700)
			_ = os.WriteFile(req.DstPath, []byte("arc"), 0o600)
			return "mirror", req.ExpectedSHA256, nil
		}
		rep, code, err := svc.Update(ctx, port.UpdateRequest{Background: true})
		if err != nil || code != 0 || rep.Action != "updated" || rep.DownloadSource != "mirror" {
			t.Fatalf("slow download with renewal = (%+v, %d, %v)", rep, code, err)
		}

		// Update B sees active pendingAttempt -> already_running, ZERO download!
		svcB, stB, fB, _, _, _, nowB := newHarness(t, "2.0.2", config.Profile{})
		_ = stB.SaveState(port.UpdateState{
			SchemaVersion: 1,
			PendingAttempt: &port.PendingUpdateAttempt{
				AttemptID: "other-active", PID: os.Getpid(), CreatedAtUnix: *nowB - 10,
			},
		})
		repB, codeB, _ := svcB.Update(ctx, port.UpdateRequest{Background: true})
		if codeB != 0 || repB.Action != "skipped" || repB.Reason != "already_running" || fB.resolveCalls.Load() != 0 {
			t.Fatalf("Update B under active pendingAttempt = (%+v, %d) calls=%d", repB, codeB, fB.resolveCalls.Load())
		}
	})

	// 3. Stage 1->2 lock handoff & early-failure cleanup matrix (brief holder, prolonged lock, cancelled ctx,
	//    uninstall L1a vs L2 EX split, AttemptID replaced before cleanup).
	t.Run("stage1_to_stage2_handoff_and_early_failure_cleanup", func(t *testing.T) {
		// (a) Brief holder of update.flock (<50ms) during Stage 1->2 transition succeeds via AcquireLockWithWait!
		svc1, st1, _, _, _, bin1, _ := newHarness(t, "2.0.2", config.Profile{})
		bin1.commitFn = func(ctx context.Context, req port.BinaryCommitRequest) (port.BinaryCommitResult, error) {
			uHold, acq, err := st1.TryLock()
			if err != nil || !acq {
				return port.BinaryCommitResult{Action: "failed"}, fmt.Errorf("expected update.flock released before Stage 2")
			}
			go func() {
				time.Sleep(30 * time.Millisecond)
				uHold()
			}()
			u, acq2, err := req.AcquireUpdateLock()
			if err != nil || !acq2 {
				return port.BinaryCommitResult{Action: "failed"}, fmt.Errorf("AcquireUpdateLock failed after brief holder: %v", err)
			}
			defer u()
			if req.OnCommitted != nil {
				_ = req.OnCommitted()
			}
			_ = os.Remove(req.StagedArchivePath)
			_ = os.Remove(req.StagedPath)
			return port.BinaryCommitResult{Action: "updated", PreviousVersion: "2.0.2", StablePath: "/tmp/b", CommittedSHA256: req.ExpectedSHA256}, nil
		}
		if rep, c, err := svc1.Update(ctx, port.UpdateRequest{}); err != nil || c != 0 || rep.Action != "updated" {
			t.Fatalf("brief holder handoff failed: (%+v, %d, %v)", rep, c, err)
		}

		// (b) Stage 2 request ctx cancelled -> independent 2s cleanup ctx STILL clears pendingAttempt & .stage-*!
		svc2, st2, _, _, _, bin2, _ := newHarness(t, "2.0.2", config.Profile{})
		reqCtx, cancelReq := context.WithCancel(context.Background())
		var stagedArc2, stagedBin2 string
		bin2.commitFn = func(ctx context.Context, req port.BinaryCommitRequest) (port.BinaryCommitResult, error) {
			stagedArc2, stagedBin2 = req.StagedArchivePath, req.StagedPath
			cancelReq()
			return port.BinaryCommitResult{Action: "failed", Reason: "cancelled"}, context.Canceled
		}
		_, code2, _ := svc2.Update(reqCtx, port.UpdateRequest{})
		if code2 != 1 {
			t.Fatalf("cancelled Stage 2 expected exit 1, got %d", code2)
		}
		if s2, _ := st2.LoadState(); s2.PendingAttempt != nil {
			t.Fatalf("independent cleanup ctx did not clear pendingAttempt!")
		}
		if _, err := os.Lstat(stagedArc2); !os.IsNotExist(err) {
			t.Fatalf("staged archive not cleaned on cancelled ctx")
		}
		if _, err := os.Lstat(stagedBin2); !os.IsNotExist(err) {
			t.Fatalf("staged bin not cleaned on cancelled ctx")
		}

		// (c) Uninstall split: L1a EX (L2 free) cleans immediately; L1a+L2 EX yields immediately without touching update-stage!
		svc3, st3, _, _, _, bin3, _ := newHarness(t, "2.0.2", config.Profile{})
		var arc3, binP3 string
		bin3.commitFn = func(ctx context.Context, req port.BinaryCommitRequest) (port.BinaryCommitResult, error) {
			arc3, binP3 = req.StagedArchivePath, req.StagedPath
			return port.BinaryCommitResult{Action: "failed", Reason: "uninstall_in_progress"}, port.ErrUninstallInProgress
		}
		_, _, _ = svc3.Update(ctx, port.UpdateRequest{})
		if _, err := os.Lstat(arc3); !os.IsNotExist(err) {
			t.Fatalf("L1a-only uninstall (L2 free) should immediately clean staged archive")
		}
		if _, err := os.Lstat(binP3); !os.IsNotExist(err) {
			t.Fatalf("L1a-only uninstall (L2 free) should immediately clean staged bin")
		}
		if s3, _ := st3.LoadState(); s3.PendingAttempt != nil {
			t.Fatalf("L1a-only uninstall (L2 free) should clear pendingAttempt")
		}

		// Now hold L2 EX during Stage 2 return -> 0ms TryLock yields without touching update-stage/!
		svc4, st4, _, _, _, bin4, _ := newHarness(t, "2.0.2", config.Profile{})
		var arc4, binP4 string
		var uL2Hold func()
		bin4.commitFn = func(ctx context.Context, req port.BinaryCommitRequest) (port.BinaryCommitResult, error) {
			arc4, binP4 = req.StagedArchivePath, req.StagedPath
			u, acq, err := paths.TryAcquireFileLock(paths.LifecycleCacheLockPath(filepath.Dir(st4.StageDir())))
			if err != nil || !acq {
				t.Fatalf("hold L2 EX: %v", err)
			}
			uL2Hold = u
			return port.BinaryCommitResult{Action: "failed", Reason: "uninstall_in_progress"}, port.ErrUninstallInProgress
		}
		_, _, _ = svc4.Update(ctx, port.UpdateRequest{})
		if uL2Hold != nil {
			uL2Hold()
		}
		if _, err := os.Lstat(binP4); err != nil {
			t.Fatalf("under L2 EX, early-failure cleanup must NOT touch update-stage/ without lock!")
		}
		_ = arc4

		// (d) AttemptID replaced before cleanup acquires lock -> ZERO deletion of newer tx state/staged files!
		svc5, st5, _, _, _, bin5, _ := newHarness(t, "2.0.2", config.Profile{})
		bin5.commitFn = func(ctx context.Context, req port.BinaryCommitRequest) (port.BinaryCommitResult, error) {
			// Replace pendingAttempt with a newer AttemptID before returning failure!
			s, _ := st5.LoadState()
			s.PendingAttempt = &port.PendingUpdateAttempt{
				AttemptID: "newer-attempt-id", PID: os.Getpid(), StagedBinPath: "/keep/newer", CreatedAtUnix: 1700001005,
			}
			_ = st5.SaveState(s)
			return port.BinaryCommitResult{Action: "failed", Reason: "commit_failed"}, errors.New("boom")
		}
		_, _, _ = svc5.Update(ctx, port.UpdateRequest{})
		if s5, _ := st5.LoadState(); s5.PendingAttempt == nil || s5.PendingAttempt.AttemptID != "newer-attempt-id" {
			t.Fatalf("cleanup overwrote newer AttemptID: %+v", s5.PendingAttempt)
		}
	})

	// 4. Rule 0: --post-apply under AGENT_HUD_OFFLINE=1 runs 5 conservative steps; concurrent upgrade to 2.0.4 -> superseded!
	t.Run("rule0_offline_post_apply_and_locked_superseded_guard", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("POSIX post-apply asset reconciliation test runs on Unix")
		}
		tmp := t.TempDir()
		dd := filepath.Join(tmp, "data")
		cd := filepath.Join(tmp, "cache")
		claudeDir := filepath.Join(tmp, "claude")
		agyDir := filepath.Join(tmp, "agy")
		agyHooks := filepath.Join(tmp, "agy-hooks", "hooks.json")
		agySkills := filepath.Join(tmp, "agy-skills")
		codexDir := filepath.Join(tmp, "codex")
		env := map[string]string{
			"HOME":                       tmp,
			"AGENT_HUD_DATA_DIR":         dd,
			"XDG_CACHE_HOME":             cd,
			"CLAUDE_CONFIG_DIR":          claudeDir,
			"ANTIGRAVITY_CLI_CONFIG_DIR": agyDir,
			"ANTIGRAVITY_HOOKS_PATH":     agyHooks,
			"ANTIGRAVITY_SKILLS_DIR":     agySkills,
			"CODEX_HOME":                 codexDir,
			"AGENT_HUD_OFFLINE":          "1",
		}
		binDir := filepath.Join(dd, "bin")
		_ = os.MkdirAll(binDir, 0o700)
		bin203 := []byte("#!/bin/sh\necho 'agent-hud 2.0.3'\n")
		sha203 := shaHexOf(string(bin203))
		bp := filepath.Join(binDir, "agent-hud")
		_ = os.WriteFile(bp, bin203, 0o755)
		mb, _ := json.Marshal(paths.ManagedBinaryMetadata{
			SchemaVersion: 1, BinaryName: "agent-hud", SHA256: sha203, InstalledAtUnix: 1700000000, PublishGenID: "2030203020302030",
		})
		_ = os.WriteFile(filepath.Join(binDir, ".agent-hud-managed.json"), mb, 0o600)

		// Wire Claude (old managed SKILL.md) + Agy (user-modified foreign SKILL.md); leave Pi & Codex UNINSTALLED!
		store := settings.NewJSONSettingsStore(
			settings.WithEnv(env),
			settings.WithEmbeddedPiPackage(agenthud.PiPackageFS, "2.0.3"),
		)
		if _, err := store.Wire("claude", bp, false); err != nil {
			t.Fatal(err)
		}
		if _, err := store.Wire("agy", bp, false); err != nil {
			t.Fatal(err)
		}
		// Make Claude SKILL.md outdated (still matching wire-state SHA -> outdated_managed!)
		claudeSkill := filepath.Join(claudeDir, "skills", "agent-hud", "SKILL.md")
		oldSkillContent := []byte("# old managed skill\n")
		_ = os.WriteFile(claudeSkill, oldSkillContent, 0o600)
		wsClaudePath := filepath.Join(dd, "wire-state", "claude.json")
		wsRaw, _ := os.ReadFile(wsClaudePath)
		var wsMap map[string]any
		_ = json.Unmarshal(wsRaw, &wsMap)
		wsMap["skillSha256"] = shaHexOf(string(oldSkillContent))
		wsBytes, _ := json.Marshal(wsMap)
		_ = os.WriteFile(wsClaudePath, wsBytes, 0o600)

		// Modify Agy SKILL.md without updating wire-state -> foreign_preserved!
		agySkill := filepath.Join(agySkills, "agent-hud", "SKILL.md")
		userAgy := []byte("# user customized agy skill\n")
		_ = os.WriteFile(agySkill, userAgy, 0o600)

		// Also create an existing outdated pi-package (so pi.package updates; test uninstalled pi separately too!)
		piPkgDir := filepath.Join(dd, "pi-package")
		_ = os.MkdirAll(piPkgDir, 0o700)
		_ = os.WriteFile(filepath.Join(piPkgDir, ".manifest.json"), []byte(`{"binaryVersion":"2.0.2","files":{}}`), 0o600)

		pm := paths.NewPathManager(paths.WithWinEnvPathStore(paths.NewMemoryWinEnvPathStore("", paths.WinRegExpandSZ)), paths.WithDisallowRealWindowsRegistry())
		binMgr := paths.NewBinaryManager(paths.WithBinaryPathConfigurator(pm))
		dCtrl := &fakeDaemonCtrlForUpdate{shutdownRes: port.DaemonShutdownResult{Action: "shutdown"}}

		svc := app.NewUpdateService("2.0.3", &fakeUpdateConfigStore{global: config.Profile{}}, &fakeReleaseFetcher{}, &fakeArchiveVerifier{}, binMgr, update.NewStateStore(cd), &fakePostApplyRunner{}, pm, store, dCtrl, time.Now)
		rep, code, err := svc.Update(ctx, port.UpdateRequest{
			PostApply:       true,
			FromVersion:     "2.0.2",
			ExpectedVersion: "2.0.3",
			ExpectedSHA256:  sha203,
			Env:             env,
		})
		if err != nil || code != 0 || !rep.OK || rep.Action != "post_applied" {
			t.Fatalf("offline --post-apply = (%+v, %d, %v)", rep, code, err)
		}
		// Claude SKILL updated, Agy user SKILL preserved, Codex zero new files, Pi package updated, unregistered symlink NOT created!
		if cAfter, _ := os.ReadFile(claudeSkill); string(cAfter) == string(oldSkillContent) {
			t.Fatalf("expected Claude managed SKILL.md updated")
		}
		if aAfter, _ := os.ReadFile(agySkill); string(aAfter) != string(userAgy) {
			t.Fatalf("Agy user-modified SKILL.md was overwritten!")
		}
		if _, err := os.Lstat(codexDir); !os.IsNotExist(err) {
			t.Fatalf("unwired Codex dir was created during --post-apply!")
		}
		if _, err := os.Lstat(filepath.Join(tmp, ".local", "bin", "agent-hud")); !os.IsNotExist(err) {
			t.Fatalf("unregistered symlink was created during --post-apply!")
		}
		if dCtrl.calls.Load() != 1 {
			t.Fatalf("expected daemon ShutdownIfOutdated called once")
		}

		// Interleaving superseded check: concurrent upgrade publishes 2.0.4 before asset write locks -> superseded, zero 2.0.3 write!
		bin204 := []byte("#!/bin/sh\necho 'agent-hud 2.0.4'\n")
		sha204 := shaHexOf(string(bin204))
		_ = os.WriteFile(bp, bin204, 0o755)
		mb204, _ := json.Marshal(paths.ManagedBinaryMetadata{
			SchemaVersion: 1, BinaryName: "agent-hud", SHA256: sha204, InstalledAtUnix: 1700000100, PublishGenID: "2040204020402040",
		})
		_ = os.WriteFile(filepath.Join(binDir, ".agent-hud-managed.json"), mb204, 0o600)
		// Write marker version 2.0.4 in pi-package manifest to prove 2.0.3 does NOT overwrite it!
		_ = os.WriteFile(filepath.Join(piPkgDir, ".manifest.json"), []byte(`{"binaryVersion":"2.0.4","files":{}}`), 0o600)

		repSup, codeSup, errSup := svc.Update(ctx, port.UpdateRequest{
			PostApply:       true,
			FromVersion:     "2.0.2",
			ExpectedVersion: "2.0.3",
			ExpectedSHA256:  sha203,
			Env:             env,
		})
		if errSup != nil || codeSup != 0 || repSup.Action != "skipped" || repSup.Reason != "superseded" {
			t.Fatalf("superseded --post-apply = (%+v, %d, %v), want skipped/superseded", repSup, codeSup, errSup)
		}
		if mAfter, _ := os.ReadFile(filepath.Join(piPkgDir, ".manifest.json")); !strings.Contains(string(mAfter), "2.0.4") {
			t.Fatalf("superseded 2.0.3 --post-apply overwrote 2.0.4 pi-package: %s", string(mAfter))
		}
	})

	_ = sync.Mutex{}
}

type fakeManagedAssetsForReview struct {
	piErr    error
	skillErr error
}

func (f *fakeManagedAssetsForReview) EnsureManagedPiPackageForUpdate(port.ExpectedBinaryIdentity) (port.PostApplyAction, error) {
	if f.piErr != nil {
		return port.PostApplyAction{ID: "pi.package", Status: "failed", Message: f.piErr.Error()}, f.piErr
	}
	return port.PostApplyAction{ID: "pi.package", Status: "skipped"}, nil
}

func (f *fakeManagedAssetsForReview) EnsureManagedSkillForUpdate(host string, _ port.ExpectedBinaryIdentity) (port.PostApplyAction, error) {
	if f.skillErr != nil {
		return port.PostApplyAction{ID: "host." + host + ".skill", Status: "failed", Message: f.skillErr.Error()}, f.skillErr
	}
	return port.PostApplyAction{ID: "host." + host + ".skill", Status: "skipped"}, nil
}

func TestUpdateService_ReviewFixes_CooldownFormulaRules0To5AndWarnings(t *testing.T) {
	ctx := context.Background()
	binSHA := shaHexOf("new-bin-2.0.3")

	t.Run("cooldown_formula_backoff_expiry_shortened_interval_and_attempt_anchor", func(t *testing.T) {
		now := int64(1700010000)
		// 1. FailureCount > 0 and backoff expired -> MUST NOT be blocked by recent LastCheckUnix!
		stBackoffExpired := port.UpdateState{
			FailureCount:    2,
			LastCheckUnix:   now - 120, // within 24h normal interval!
			NextAllowedUnix: now - 1,   // backoff expired!
		}
		if inCool, reason := app.IsUpdateInCooldown(stBackoffExpired, now, 24); inCool {
			t.Fatalf("expired backoff must retry immediately even if LastCheckUnix is recent, got inCool=%v reason=%q", inCool, reason)
		}

		// 2. FailureCount == 0 and user shortened interval from 168h -> 1h: min(nextAllowed, anchor+interval) expires!
		stShortened := port.UpdateState{
			FailureCount:    0,
			LastCheckUnix:   now - 4000,   // > 1h ago
			NextAllowedUnix: now + 500000, // old 168h window
		}
		if inCool, reason := app.IsUpdateInCooldown(stShortened, now, 1); inCool {
			t.Fatalf("shortened interval (1h) must honor min(nextAllowed, anchor+interval), got inCool=%v reason=%q", inCool, reason)
		}

		// 3. FailureCount == 0, LastCheckUnix == 0, LastAttemptUnix recent, NextAllowedUnix == 0 -> anchor = max(check, attempt)!
		stAttemptAnchor := port.UpdateState{
			FailureCount:    0,
			LastCheckUnix:   0,
			LastAttemptUnix: now - 60,
			NextAllowedUnix: 0,
		}
		if inCool, reason := app.IsUpdateInCooldown(stAttemptAnchor, now, 24); !inCool || reason != "cooldown" {
			t.Fatalf("LastAttemptUnix anchor must trigger cooldown, got inCool=%v reason=%q", inCool, reason)
		}
	})

	t.Run("rule5_foreground_check_persists_state_on_success_and_preserves_on_failure", func(t *testing.T) {
		now := int64(1700020000)
		cacheDir := t.TempDir()
		stStore := update.NewStateStore(cacheDir)
		fetcher := &fakeReleaseFetcher{latestTag: "v2.0.3", checksums: defaultTestChecksums("2.0.3", binSHA)}
		svc := app.NewUpdateService("2.0.2", &fakeUpdateConfigStore{}, fetcher, &fakeArchiveVerifier{}, &fakeBinaryInstallerForUpdate{eligOK: true}, stStore, &fakePostApplyRunner{}, nil, nil, nil, func() time.Time { return time.Unix(now, 0) })

		// Pre-populate failureCount=2 to verify successful --check clears failureCount and refreshes update.json!
		_ = stStore.SaveState(port.UpdateState{SchemaVersion: 1, FailureCount: 2, NextAllowedUnix: now + 900})

		rep, code, err := svc.Update(ctx, port.UpdateRequest{Check: true})
		if err != nil || code != 0 || !rep.OK || rep.Action != "update_available" || rep.LatestVersion != "2.0.3" {
			t.Fatalf("fg --check = (%+v, %d, %v)", rep, code, err)
		}
		if rep.NextAllowedUnix != now+24*3600 {
			t.Fatalf("fg --check NextAllowedUnix = %d, want %d", rep.NextAllowedUnix, now+24*3600)
		}
		st, ok := stStore.LoadState()
		if !ok || st.LatestVersion != "2.0.3" || st.LastCheckUnix != now || st.LastAttemptUnix != now || st.LastSuccessUnix != now || st.NextAllowedUnix != now+24*3600 || st.FailureCount != 0 {
			t.Fatalf("fg --check did not persist expected update.json state: %+v", st)
		}

		// Failure on subsequent --check MUST NOT pollute failureCount or LastCheckUnix!
		fetcher.latestErr = errors.New("offline timeout")
		_, codeFail, _ := svc.Update(ctx, port.UpdateRequest{Check: true})
		if codeFail != 1 {
			t.Fatalf("fg --check failure expected exit 1, got %d", codeFail)
		}
		stAfter, _ := stStore.LoadState()
		if stAfter.FailureCount != 0 || stAfter.LastCheckUnix != now {
			t.Fatalf("fg --check failure polluted update.json: %+v", stAfter)
		}
	})

	t.Run("rule4_bg_mode_off_updates_attempt_preserving_last_check_and_ineligible_clears_failure_count", func(t *testing.T) {
		now := int64(1700030000)
		cacheDir := t.TempDir()
		stStore := update.NewStateStore(cacheDir)
		_ = stStore.SaveState(port.UpdateState{
			SchemaVersion:   1,
			LastCheckUnix:   now - 5000,
			LastSuccessUnix: now - 5000,
			NextAllowedUnix: now + 3600,
			LatestVersion:   "2.0.3",
		})
		offCfg := config.Profile{}
		offCfg.Update.Mode = "off"
		fetcher := &fakeReleaseFetcher{latestTag: "v2.0.4"}
		svc := app.NewUpdateService("2.0.2", &fakeUpdateConfigStore{global: offCfg}, fetcher, &fakeArchiveVerifier{}, &fakeBinaryInstallerForUpdate{eligOK: true}, stStore, &fakePostApplyRunner{}, nil, nil, nil, func() time.Time { return time.Unix(now, 0) })

		rep, code, err := svc.Update(ctx, port.UpdateRequest{Background: true})
		if err != nil || code != 0 || rep.Action != "skipped" || rep.Reason != "disabled" || fetcher.resolveCalls.Load() != 0 {
			t.Fatalf("bg mode=off = (%+v, %d, %v) calls=%d", rep, code, err, fetcher.resolveCalls.Load())
		}
		st, ok := stStore.LoadState()
		if !ok || st.LastAttemptUnix != now || st.LastAction != "skipped" || st.LastReason != "disabled" ||
			st.LastCheckUnix != now-5000 || st.LastSuccessUnix != now-5000 || st.NextAllowedUnix != now+3600 || st.LatestVersion != "2.0.3" {
			t.Fatalf("bg mode=off state = %+v, want preserved check/success/next/latest and updated attempt/action/reason", st)
		}

		// recordBgIneligible must clear prior FailureCount to 0 so subsequent cooldown is not mislabeled backoff!
		cacheDir2 := t.TempDir()
		stStore2 := update.NewStateStore(cacheDir2)
		_ = stStore2.SaveState(port.UpdateState{SchemaVersion: 1, FailureCount: 3, NextAllowedUnix: now - 10})
		svcDev := app.NewUpdateService("dev", &fakeUpdateConfigStore{}, fetcher, &fakeArchiveVerifier{}, &fakeBinaryInstallerForUpdate{eligOK: true}, stStore2, &fakePostApplyRunner{}, nil, nil, nil, func() time.Time { return time.Unix(now, 0) })
		_, code2, _ := svcDev.Update(ctx, port.UpdateRequest{Background: true})
		if code2 != 0 {
			t.Fatalf("dev bg exit=%d, want 0", code2)
		}
		st2, _ := stStore2.LoadState()
		if st2.FailureCount != 0 {
			t.Fatalf("recordBgIneligible left FailureCount=%d, want 0", st2.FailureCount)
		}
	})

	t.Run("rule2_uninstall_in_progress_action_and_bg_exit_code_consistent", func(t *testing.T) {
		now := int64(1700040000)
		cacheDir := t.TempDir()
		stStore := update.NewStateStore(cacheDir)
		// Hold L2 EX lock to trigger ErrUninstallInProgress in Stage 1!
		uL2, acq, err := paths.TryAcquireFileLock(paths.LifecycleCacheLockPath(cacheDir))
		if err != nil || !acq {
			t.Fatalf("hold L2 EX: %v", err)
		}
		defer uL2()

		fetcher := &fakeReleaseFetcher{latestTag: "v2.0.3", checksums: defaultTestChecksums("2.0.3", binSHA)}
		svc := app.NewUpdateService("2.0.2", &fakeUpdateConfigStore{}, fetcher, &fakeArchiveVerifier{}, &fakeBinaryInstallerForUpdate{eligOK: true}, stStore, &fakePostApplyRunner{}, nil, nil, nil, func() time.Time { return time.Unix(now, 0) })

		repFg, codeFg, _ := svc.Update(ctx, port.UpdateRequest{})
		if codeFg != 1 || repFg.OK || repFg.Action != "failed" || repFg.Reason != "uninstall_in_progress" {
			t.Fatalf("Stage 1 fg ErrUninstallInProgress = (%+v, %d), want failed/uninstall_in_progress exit 1", repFg, codeFg)
		}
		repBg, codeBg, _ := svc.Update(ctx, port.UpdateRequest{Background: true})
		if codeBg != 0 || repBg.Action != "failed" || repBg.Reason != "uninstall_in_progress" {
			t.Fatalf("Stage 1 bg ErrUninstallInProgress = (%+v, %d), want failed/uninstall_in_progress exit 0", repBg, codeBg)
		}
		uL2()

		// Stage 2 ErrUninstallInProgress under --background -> action="failed", reason="uninstall_in_progress", exit 0!
		binInst2 := &fakeBinaryInstallerForUpdate{
			eligOK: true,
			commitFn: func(context.Context, port.BinaryCommitRequest) (port.BinaryCommitResult, error) {
				return port.BinaryCommitResult{Action: "failed", Reason: "uninstall_in_progress"}, port.ErrUninstallInProgress
			},
		}
		svc2 := app.NewUpdateService("2.0.2", &fakeUpdateConfigStore{}, fetcher, &fakeArchiveVerifier{}, binInst2, update.NewStateStore(t.TempDir()), &fakePostApplyRunner{}, nil, nil, nil, func() time.Time { return time.Unix(now, 0) })
		repS2Bg, codeS2Bg, _ := svc2.Update(ctx, port.UpdateRequest{Background: true})
		if codeS2Bg != 0 || repS2Bg.Action != "failed" || repS2Bg.Reason != "uninstall_in_progress" {
			t.Fatalf("Stage 2 bg ErrUninstallInProgress = (%+v, %d), want failed/uninstall_in_progress exit 0", repS2Bg, codeS2Bg)
		}
	})

	t.Run("rule0_post_apply_uninstall_in_progress_strict_hex_and_persisted_warnings", func(t *testing.T) {
		svcBase := app.NewUpdateService("2.0.3", &fakeUpdateConfigStore{}, &fakeReleaseFetcher{}, &fakeArchiveVerifier{}, &fakeBinaryInstallerForUpdate{eligOK: true}, update.NewStateStore(t.TempDir()), &fakePostApplyRunner{}, nil, &fakeManagedAssetsForReview{piErr: port.ErrUninstallInProgress}, nil, time.Now)

		// Uppercase hex or whitespace-wrapped hex MUST be rejected with exit 2!
		for _, badHex := range []string{strings.Repeat("A", 64), " " + strings.Repeat("a", 64), strings.Repeat("a", 64) + " "} {
			_, code, _ := svcBase.Update(ctx, port.UpdateRequest{
				PostApply:       true,
				ExpectedVersion: "2.0.3",
				ExpectedSHA256:  badHex,
			})
			if code != 2 {
				t.Fatalf("expected exit 2 for non-canonical expected-sha256 %q, got %d", badHex, code)
			}
		}

		// ErrUninstallInProgress returned by EnsureManagedPiPackageForUpdate MUST abort with ok=false, action="failed", reason="uninstall_in_progress", exit 1!
		repPA, codePA, errPA := svcBase.Update(ctx, port.UpdateRequest{
			PostApply:       true,
			ExpectedVersion: "2.0.3",
			ExpectedSHA256:  strings.Repeat("a", 64),
		})
		if codePA != 1 || repPA.OK || repPA.Action != "failed" || repPA.Reason != "uninstall_in_progress" || !errors.Is(errPA, port.ErrUninstallInProgress) {
			t.Fatalf("post-apply ErrUninstallInProgress = (%+v, %d, %v), want ok=false failed/uninstall_in_progress exit 1", repPA, codePA, errPA)
		}

		// Stage 2 CleanupErr + Stage 3 failed PostApplyAction persisted into UpdateState.PostApplyWarnings!
		stWarn := update.NewStateStore(t.TempDir())
		fetcher := &fakeReleaseFetcher{latestTag: "v2.0.3", checksums: defaultTestChecksums("2.0.3", binSHA)}
		binWarn := &fakeBinaryInstallerForUpdate{
			eligOK: true,
			commitFn: func(_ context.Context, req port.BinaryCommitRequest) (port.BinaryCommitResult, error) {
				u, _, _ := req.AcquireUpdateLock()
				defer u()
				if req.OnCommitted != nil {
					_ = req.OnCommitted()
				}
				return port.BinaryCommitResult{
					Action:          "updated",
					PreviousVersion: "2.0.2",
					StablePath:      "/tmp/agent-hud",
					CommittedSHA256: req.ExpectedSHA256,
					CleanupErr:      errors.New("stage cleanup busy"),
				}, nil
			},
		}
		paWarn := &fakePostApplyRunner{
			actions: []port.PostApplyAction{{ID: "daemon.recycle", Status: "failed", Message: "daemon busy"}},
		}
		svcWarn := app.NewUpdateService("2.0.2", &fakeUpdateConfigStore{}, fetcher, &fakeArchiveVerifier{}, binWarn, stWarn, paWarn, nil, nil, nil, time.Now)
		repW, codeW, errW := svcWarn.Update(ctx, port.UpdateRequest{})
		if errW != nil || codeW != 0 || repW.Action != "updated" {
			t.Fatalf("update with post-apply warnings = (%+v, %d, %v)", repW, codeW, errW)
		}
		stLoaded, ok := stWarn.LoadState()
		if !ok || len(stLoaded.PostApplyWarnings) < 2 {
			t.Fatalf("expected CleanupErr and failed PostApplyAction persisted in PostApplyWarnings, got %+v", stLoaded.PostApplyWarnings)
		}
	})
}

type fakePathCfgForUpdateTruth struct {
	rep port.PathConfigReport
	err error
}

func (f *fakePathCfgForUpdateTruth) InspectPath(map[string]string) port.PathConfigReport {
	return port.PathConfigReport{}
}
func (f *fakePathCfgForUpdateTruth) InstallPath(context.Context, map[string]string, port.PathInstallOptions) (port.PathConfigReport, error) {
	return port.PathConfigReport{}, nil
}
func (f *fakePathCfgForUpdateTruth) UninstallPath(context.Context, map[string]string) (port.PathConfigReport, error) {
	return port.PathConfigReport{}, nil
}
func (f *fakePathCfgForUpdateTruth) UninstallPathForUninstall(map[string]string, port.PathUninstallOptions) (port.PathConfigReport, error) {
	return port.PathConfigReport{}, nil
}
func (f *fakePathCfgForUpdateTruth) SnapshotManagedPath(map[string]string) (*port.FrozenPathManifest, bool, error) {
	return nil, false, nil
}
func (f *fakePathCfgForUpdateTruth) RepairManagedSymlinkIfOwned(context.Context, map[string]string) (port.PathConfigReport, error) {
	return f.rep, f.err
}
func (f *fakePathCfgForUpdateTruth) RepairManagedSymlinkForUpdate(context.Context, map[string]string, port.ExpectedBinaryIdentity) (port.PathConfigReport, error) {
	return f.rep, f.err
}

func TestUpdatePostApplyPreservesDaemonFailuresPathReasonAndPostCommitWarnings(t *testing.T) {
	ctx := context.Background()
	validSHA := strings.Repeat("a", 64)

	// (a) ShutdownIfOutdated returns Action="failed", err=nil -> daemon.recycle maps to Status="failed".
	t.Run("daemon_failed_action_without_err_maps_to_failed", func(t *testing.T) {
		dCtrl := &fakeDaemonCtrlForUpdate{
			shutdownRes: port.DaemonShutdownResult{
				Action:  "failed",
				Reason:  "dial_failed",
				Message: "permission denied",
			},
		}
		svc := app.NewUpdateService("2.2.0", &fakeUpdateConfigStore{}, &fakeReleaseFetcher{}, &fakeArchiveVerifier{}, nil, update.NewStateStore(t.TempDir()), nil, nil, nil, dCtrl, time.Now)
		rep, code, err := svc.Update(ctx, port.UpdateRequest{
			PostApply:       true,
			ExpectedVersion: "2.2.0",
			ExpectedSHA256:  validSHA,
		})
		if err != nil || code != 0 {
			t.Fatalf("post-apply daemon failed = (%+v, %d, %v)", rep, code, err)
		}
		if len(rep.PostApplyActions) != 1 || rep.PostApplyActions[0].ID != "daemon.recycle" || rep.PostApplyActions[0].Status != "failed" {
			t.Fatalf("expected daemon.recycle Status=failed, got %+v", rep.PostApplyActions)
		}
	})

	// (b) ShutdownIfOutdated returns Reason="uninstall_in_progress", err=nil -> failUninstall exit 1 without panic.
	t.Run("daemon_uninstall_in_progress_nil_err_fails_cleanly", func(t *testing.T) {
		dCtrl := &fakeDaemonCtrlForUpdate{
			shutdownRes: port.DaemonShutdownResult{
				Action:  "failed",
				Reason:  "uninstall_in_progress",
				Message: "uninstall is already in progress",
			},
		}
		svc := app.NewUpdateService("2.2.0", &fakeUpdateConfigStore{}, &fakeReleaseFetcher{}, &fakeArchiveVerifier{}, nil, update.NewStateStore(t.TempDir()), nil, nil, nil, dCtrl, time.Now)
		rep, code, err := svc.Update(ctx, port.UpdateRequest{
			PostApply:       true,
			ExpectedVersion: "2.2.0",
			ExpectedSHA256:  validSHA,
		})
		if code != 1 || rep.OK || rep.Action != "failed" || rep.Reason != "uninstall_in_progress" || !errors.Is(err, port.ErrUninstallInProgress) {
			t.Fatalf("daemon uninstall_in_progress = (%+v, %d, %v), want exit 1 failed/uninstall_in_progress", rep, code, err)
		}
	})

	// (c) path.symlink normalizes up_to_date empty reason AND preserves "<reason>: <detail>" on failure.
	t.Run("path_symlink_up_to_date_and_structured_failure_prefix", func(t *testing.T) {
		pUpToDate := &fakePathCfgForUpdateTruth{
			rep: port.PathConfigReport{OK: true, Action: "up_to_date", Reason: "", SymlinkPath: "/tmp/bin/agent-hud"},
		}
		svc1 := app.NewUpdateService("2.2.0", &fakeUpdateConfigStore{}, &fakeReleaseFetcher{}, &fakeArchiveVerifier{}, nil, update.NewStateStore(t.TempDir()), nil, pUpToDate, nil, nil, time.Now)
		rep1, code1, _ := svc1.Update(ctx, port.UpdateRequest{PostApply: true, ExpectedVersion: "2.2.0", ExpectedSHA256: validSHA})
		if code1 != 0 || len(rep1.PostApplyActions) != 1 || rep1.PostApplyActions[0].Status != "skipped" || rep1.PostApplyActions[0].Message != "up_to_date" {
			t.Fatalf("path.symlink up_to_date = %+v (code=%d), want skipped/up_to_date", rep1.PostApplyActions, code1)
		}

		pCorrupt := &fakePathCfgForUpdateTruth{
			rep: port.PathConfigReport{Action: "failed", Reason: "corrupt_metadata", Error: "unexpected EOF"},
			err: errors.New("unexpected EOF"),
		}
		svc2 := app.NewUpdateService("2.2.0", &fakeUpdateConfigStore{}, &fakeReleaseFetcher{}, &fakeArchiveVerifier{}, nil, update.NewStateStore(t.TempDir()), nil, pCorrupt, nil, nil, time.Now)
		rep2, code2, _ := svc2.Update(ctx, port.UpdateRequest{PostApply: true, ExpectedVersion: "2.2.0", ExpectedSHA256: validSHA})
		if code2 != 0 || len(rep2.PostApplyActions) != 1 || rep2.PostApplyActions[0].Status != "failed" || !strings.HasPrefix(rep2.PostApplyActions[0].Message, "corrupt_metadata:") {
			t.Fatalf("path.symlink corrupt_metadata = %+v (code=%d), want failed with corrupt_metadata: prefix", rep2.PostApplyActions, code2)
		}
	})

	// (d) Post-commit CleanupErr/StateSaveErr populate redacted PostCommitWarnings (json:"-"), exit 0.
	t.Run("post_commit_warnings_populated_redacted_and_hidden_from_json", func(t *testing.T) {
		binBytes := []byte("new-bin-2.2.0")
		sum := sha256.Sum256(binBytes)
		binSHA := hex.EncodeToString(sum[:])
		stStore := update.NewStateStore(t.TempDir())
		fetcher := &fakeReleaseFetcher{
			latestTag: "v2.2.0",
			checksums: defaultTestChecksums("2.2.0", binSHA),
		}
		binInst := &fakeBinaryInstallerForUpdate{
			eligOK: true,
			commitFn: func(_ context.Context, req port.BinaryCommitRequest) (port.BinaryCommitResult, error) {
				u, _, _ := req.AcquireUpdateLock()
				defer u()
				if req.OnCommitted != nil {
					_ = req.OnCommitted()
				}
				return port.BinaryCommitResult{
					Action:          "updated",
					PreviousVersion: "2.1.0",
					StablePath:      "/tmp/agent-hud",
					CommittedSHA256: req.ExpectedSHA256,
					CleanupErr:      errors.New("remove stage failed token sk-secret123456"),
					StateSaveErr:    errors.New("save state failed token sk-secret999999"),
				}, nil
			},
		}
		svc := app.NewUpdateService("2.1.0", &fakeUpdateConfigStore{}, fetcher, &fakeArchiveVerifier{}, binInst, stStore, &fakePostApplyRunner{}, nil, nil, nil, time.Now)
		rep, code, err := svc.Update(ctx, port.UpdateRequest{})
		if err != nil || code != 0 || rep.Action != "updated" {
			t.Fatalf("post-commit warnings update = (%+v, %d, %v)", rep, code, err)
		}
		if len(rep.PostCommitWarnings) != 2 {
			t.Fatalf("expected 2 PostCommitWarnings, got %+v", rep.PostCommitWarnings)
		}
		joined := strings.Join(rep.PostCommitWarnings, "\n")
		if !strings.Contains(joined, "stage_cleanup:") || !strings.Contains(joined, "state_save:") {
			t.Fatalf("missing stage_cleanup/state_save prefixes: %q", joined)
		}
		if strings.Contains(joined, "sk-secret123456") || strings.Contains(joined, "sk-secret999999") {
			t.Fatalf("PostCommitWarnings leaked secret: %q", joined)
		}
		rawJSON, _ := json.Marshal(rep)
		if strings.Contains(strings.ToLower(string(rawJSON)), "postcommitwarnings") {
			t.Fatalf("PostCommitWarnings leaked into public JSON: %s", string(rawJSON))
		}
	})
}

type failingNthSaveUpdateStateStore struct {
	inner     *update.StateStore
	failOnNth int
	failErr   error
	saveCount atomic.Int32
}

func (f *failingNthSaveUpdateStateStore) TryLock() (func(), bool, error) { return f.inner.TryLock() }
func (f *failingNthSaveUpdateStateStore) AcquireLockWithWait(ctx context.Context, maxWait time.Duration) (func(), bool, error) {
	return f.inner.AcquireLockWithWait(ctx, maxWait)
}
func (f *failingNthSaveUpdateStateStore) LoadState() (port.UpdateState, bool) {
	return f.inner.LoadState()
}
func (f *failingNthSaveUpdateStateStore) LoadStateChecked() (port.UpdateState, bool, error) {
	return f.inner.LoadStateChecked()
}
func (f *failingNthSaveUpdateStateStore) SaveState(st port.UpdateState) error {
	if int(f.saveCount.Add(1)) == f.failOnNth {
		return f.failErr
	}
	return f.inner.SaveState(st)
}
func (f *failingNthSaveUpdateStateStore) IsPendingAttemptActive(att *port.PendingUpdateAttempt, nowUnix int64) bool {
	return f.inner.IsPendingAttemptActive(att, nowUnix)
}
func (f *failingNthSaveUpdateStateStore) StageDir() string { return f.inner.StageDir() }

func TestUpdateStateAllWritePathsCorruptStage2VerifyAndMirrorLeaseFailure(t *testing.T) {
	ctx := context.Background()
	binSHA := shaHexOf("new-bin-2.0.3")
	now := time.Unix(1700050000, 0)

	t.Run("stage1_initial_corrupt_aborts_without_overwriting", func(t *testing.T) {
		cacheDir := t.TempDir()
		updPath := filepath.Join(cacheDir, "sync-state", "update.json")
		if err := os.MkdirAll(filepath.Dir(updPath), 0o700); err != nil {
			t.Fatal(err)
		}
		corrupt := []byte("{corrupt-initial-update")
		if err := os.WriteFile(updPath, corrupt, 0o600); err != nil {
			t.Fatal(err)
		}
		fetcher := &fakeReleaseFetcher{latestTag: "v2.0.3", checksums: defaultTestChecksums("2.0.3", binSHA)}
		svc := app.NewUpdateService("2.0.2", &fakeUpdateConfigStore{}, fetcher, &fakeArchiveVerifier{}, &fakeBinaryInstallerForUpdate{eligOK: true}, update.NewStateStore(cacheDir), &fakePostApplyRunner{}, nil, nil, nil, func() time.Time { return now })
		rep, code, err := svc.Update(ctx, port.UpdateRequest{})
		if err == nil || code != 1 || rep.Action != "failed" || fetcher.resolveCalls.Load() != 0 {
			t.Fatalf("corrupt initial update.json = (%+v, %d, %v) calls=%d", rep, code, err, fetcher.resolveCalls.Load())
		}
		if got, _ := os.ReadFile(updPath); string(got) != string(corrupt) {
			t.Fatalf("corrupt update.json overwritten: %q", string(got))
		}
	})

	t.Run("first_pending_attempt_save_failure_aborts_stage1", func(t *testing.T) {
		injected := errors.New("initial pendingAttempt save failed")
		stWrap := &failingNthSaveUpdateStateStore{
			inner:     update.NewStateStore(t.TempDir()),
			failOnNth: 1,
			failErr:   injected,
		}
		fetcher := &fakeReleaseFetcher{latestTag: "v2.0.3", checksums: defaultTestChecksums("2.0.3", binSHA)}
		svc := app.NewUpdateService("2.0.2", &fakeUpdateConfigStore{}, fetcher, &fakeArchiveVerifier{}, &fakeBinaryInstallerForUpdate{eligOK: true}, stWrap, &fakePostApplyRunner{}, nil, nil, nil, func() time.Time { return now })
		rep, code, err := svc.Update(ctx, port.UpdateRequest{})
		if !errors.Is(err, injected) || code != 1 || rep.Action != "failed" || fetcher.resolveCalls.Load() != 0 {
			t.Fatalf("first PendingAttempt save failure = (%+v, %d, %v) calls=%d", rep, code, err, fetcher.resolveCalls.Load())
		}
	})

	t.Run("mirror2_lease_renewal_failure_aborts_stage1_preserving_original_error", func(t *testing.T) {
		// Save #1 = initial PendingAttempt, Save #2 = pre-download renewLease, Save #3 = mirror1 OnMirrorAttempt, Save #4 = mirror2 OnMirrorAttempt (FAIL!).
		injected := errors.New("mirror 2 lease renew disk full")
		stWrap := &failingNthSaveUpdateStateStore{
			inner:     update.NewStateStore(t.TempDir()),
			failOnNth: 4,
			failErr:   injected,
		}
		var commitCalled atomic.Bool
		fetcher := &fakeReleaseFetcher{
			latestTag: "v2.0.3",
			checksums: defaultTestChecksums("2.0.3", binSHA),
			downloadFn: func(_ context.Context, req port.ArchiveDownloadRequest) (string, string, error) {
				if err := req.OnMirrorAttempt(); err != nil {
					return "", "", err
				}
				if err := req.OnMirrorAttempt(); err != nil {
					return "", "", err
				}
				return "mirror", req.ExpectedSHA256, nil
			},
		}
		binInst := &fakeBinaryInstallerForUpdate{
			eligOK: true,
			commitFn: func(context.Context, port.BinaryCommitRequest) (port.BinaryCommitResult, error) {
				commitCalled.Store(true)
				return port.BinaryCommitResult{Action: "updated"}, nil
			},
		}
		svc := app.NewUpdateService("2.0.2", &fakeUpdateConfigStore{}, fetcher, &fakeArchiveVerifier{}, binInst, stWrap, &fakePostApplyRunner{}, nil, nil, nil, func() time.Time { return now })
		rep, code, err := svc.Update(ctx, port.UpdateRequest{})
		if !errors.Is(err, injected) || code != 1 || rep.Action != "failed" || commitCalled.Load() {
			t.Fatalf("mirror2 lease failure = (%+v, %d, %v) commitCalled=%v", rep, code, err, commitCalled.Load())
		}
	})

	t.Run("pre_commit_lease_renewal_failure_aborts_before_stage2", func(t *testing.T) {
		// Save #1 = initial, #2 = pre-download, #3 = mirror1, #4 = pre-commit renewLease (FAIL!).
		injected := errors.New("pre-commit lease renew failed")
		stWrap := &failingNthSaveUpdateStateStore{
			inner:     update.NewStateStore(t.TempDir()),
			failOnNth: 4,
			failErr:   injected,
		}
		var commitCalled atomic.Bool
		fetcher := &fakeReleaseFetcher{latestTag: "v2.0.3", checksums: defaultTestChecksums("2.0.3", binSHA)}
		binInst := &fakeBinaryInstallerForUpdate{
			eligOK: true,
			commitFn: func(context.Context, port.BinaryCommitRequest) (port.BinaryCommitResult, error) {
				commitCalled.Store(true)
				return port.BinaryCommitResult{Action: "updated"}, nil
			},
		}
		svc := app.NewUpdateService("2.0.2", &fakeUpdateConfigStore{}, fetcher, &fakeArchiveVerifier{}, binInst, stWrap, &fakePostApplyRunner{}, nil, nil, nil, func() time.Time { return now })
		rep, code, err := svc.Update(ctx, port.UpdateRequest{})
		if !errors.Is(err, injected) || code != 1 || rep.Action != "failed" || commitCalled.Load() {
			t.Fatalf("pre-commit lease failure = (%+v, %d, %v) commitCalled=%v", rep, code, err, commitCalled.Load())
		}
	})

	t.Run("stage2_VerifyAttempt_corrupt_returns_verify_attempt_failed_and_cleanup_preserves_corrupt_state", func(t *testing.T) {
		cacheDir := t.TempDir()
		stStore := update.NewStateStore(cacheDir)
		updPath := filepath.Join(cacheDir, "sync-state", "update.json")
		corrupt := []byte("{corrupt-before-stage2-verify")
		fetcher := &fakeReleaseFetcher{latestTag: "v2.0.3", checksums: defaultTestChecksums("2.0.3", binSHA)}
		binInst := &fakeBinaryInstallerForUpdate{
			eligOK: true,
			commitFn: func(_ context.Context, req port.BinaryCommitRequest) (port.BinaryCommitResult, error) {
				// Corrupt update.json right before Stage 2 VerifyAttempt runs.
				if err := os.WriteFile(updPath, corrupt, 0o600); err != nil {
					t.Fatal(err)
				}
				u, acq, err := req.AcquireUpdateLock()
				if err != nil || !acq {
					return port.BinaryCommitResult{Action: "failed"}, err
				}
				defer u()
				ok, vErr := req.VerifyAttempt()
				if vErr != nil {
					return port.BinaryCommitResult{Action: "failed", Reason: "verify_attempt_failed"}, vErr
				}
				if !ok {
					return port.BinaryCommitResult{Action: "skipped", Reason: "attempt_superseded"}, nil
				}
				return port.BinaryCommitResult{Action: "updated"}, nil
			},
		}
		svc := app.NewUpdateService("2.0.2", &fakeUpdateConfigStore{}, fetcher, &fakeArchiveVerifier{}, binInst, stStore, &fakePostApplyRunner{}, nil, nil, nil, func() time.Time { return now })
		rep, code, err := svc.Update(ctx, port.UpdateRequest{})
		if err == nil || code != 1 || rep.Action != "failed" || rep.Reason != "verify_attempt_failed" {
			t.Fatalf("Stage 2 VerifyAttempt corrupt = (%+v, %d, %v), want failed/verify_attempt_failed exit 1", rep, code, err)
		}
		if got, _ := os.ReadFile(updPath); string(got) != string(corrupt) {
			t.Fatalf("cleanupEarlyStage2Failure overwrote corrupt update.json: %q", string(got))
		}
	})

	t.Run("post_commit_OnCommitted_and_persistPostApplyWarnings_preserve_committed_binary_and_corrupt_state", func(t *testing.T) {
		cacheDir := t.TempDir()
		stStore := update.NewStateStore(cacheDir)
		updPath := filepath.Join(cacheDir, "sync-state", "update.json")
		corrupt := []byte("{corrupt-after-commit")
		fetcher := &fakeReleaseFetcher{latestTag: "v2.0.3", checksums: defaultTestChecksums("2.0.3", binSHA)}
		binInst := &fakeBinaryInstallerForUpdate{
			eligOK: true,
			commitFn: func(_ context.Context, req port.BinaryCommitRequest) (port.BinaryCommitResult, error) {
				u, _, _ := req.AcquireUpdateLock()
				defer u()
				// Binary committed; then update.json becomes corrupt before OnCommitted & persistPostApplyWarnings.
				if err := os.WriteFile(updPath, corrupt, 0o600); err != nil {
					t.Fatal(err)
				}
				var saveErr error
				if req.OnCommitted != nil {
					saveErr = req.OnCommitted()
				}
				return port.BinaryCommitResult{
					Action:          "updated",
					PreviousVersion: "2.0.2",
					StablePath:      "/tmp/agent-hud",
					CommittedSHA256: req.ExpectedSHA256,
					StateSaveErr:    saveErr,
				}, nil
			},
		}
		paRunner := &fakePostApplyRunner{
			actions: []port.PostApplyAction{{ID: "daemon.recycle", Status: "failed", Message: "busy"}},
		}
		svc := app.NewUpdateService("2.0.2", &fakeUpdateConfigStore{}, fetcher, &fakeArchiveVerifier{}, binInst, stStore, paRunner, nil, nil, nil, func() time.Time { return now })
		rep, code, err := svc.Update(ctx, port.UpdateRequest{})
		if err != nil || code != 0 || !rep.OK || rep.Action != "updated" {
			t.Fatalf("post-commit corrupt state should preserve committed binary result: (%+v, %d, %v)", rep, code, err)
		}
		if len(rep.PostCommitWarnings) == 0 {
			t.Fatalf("expected PostCommitWarnings to record OnCommitted / persistPostApplyWarnings error")
		}
		if got, _ := os.ReadFile(updPath); string(got) != string(corrupt) {
			t.Fatalf("OnCommitted or persistPostApplyWarnings overwrote corrupt update.json: %q", string(got))
		}
	})

	t.Run("foreground_check_on_corrupt_update_json_does_not_overwrite_with_zero_value", func(t *testing.T) {
		cacheDir := t.TempDir()
		stStore := update.NewStateStore(cacheDir)
		updPath := filepath.Join(cacheDir, "sync-state", "update.json")
		if err := os.MkdirAll(filepath.Dir(updPath), 0o700); err != nil {
			t.Fatal(err)
		}
		corrupt := []byte("{corrupt-fg-check")
		if err := os.WriteFile(updPath, corrupt, 0o600); err != nil {
			t.Fatal(err)
		}
		fetcher := &fakeReleaseFetcher{latestTag: "v2.0.3"}
		svc := app.NewUpdateService("2.0.2", &fakeUpdateConfigStore{}, fetcher, &fakeArchiveVerifier{}, &fakeBinaryInstallerForUpdate{eligOK: true}, stStore, &fakePostApplyRunner{}, nil, nil, nil, func() time.Time { return now })
		rep, code, err := svc.Update(ctx, port.UpdateRequest{Check: true})
		if err == nil || code != 1 || rep.OK || rep.Action != "failed" {
			t.Fatalf("fg --check on corrupt update.json = (%+v, %d, %v), want failed exit 1", rep, code, err)
		}
		if got, _ := os.ReadFile(updPath); string(got) != string(corrupt) {
			t.Fatalf("runForegroundCheck overwrote corrupt update.json with zero value: %q", string(got))
		}
	})
}
