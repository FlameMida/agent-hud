package paths_test

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/paths"
	"github.com/FlameMida/agent-hud/internal/port"
)

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func makeMockBinary(t *testing.T, dir, name, version string) (string, []byte) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	content := []byte("#!/bin/sh\necho \"agent-hud " + version + "\"\n")
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, content, 0o755); err != nil {
		t.Fatal(err)
	}
	return p, content
}

func makeTarGz(t *testing.T, files map[string][]byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	gw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gw)
	for name, content := range files {
		if err := tw.WriteHeader(&tar.Header{
			Name: name,
			Mode: 0o755,
			Size: int64(len(content)),
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(content); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func findRepoRootFromPaths(t *testing.T) string {
	t.Helper()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	dir := wd
	for i := 0; i < 10; i++ {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	t.Fatalf("could not locate go.mod from %s", wd)
	return ""
}

func TestInspectBinaryPathShadowingShellGuidanceAndSharedFlock(t *testing.T) {
	tmp := t.TempDir()
	dataHome := filepath.Join(tmp, "data")
	stableDir := filepath.Join(dataHome, "agent-hud", "bin")
	extDir := filepath.Join(tmp, "ext-bin")
	curBin, _ := makeMockBinary(t, filepath.Join(tmp, "src"), "agent-hud", "1.0.0")
	extBin, _ := makeMockBinary(t, extDir, "agent-hud", "0.9.0")

	// 1. Missing stable binary, not in PATH, across zsh/bash/fish and Windows powershell.
	shellCases := []struct {
		name      string
		goos      string
		shell     string
		wantShell string
		wantHint  string
	}{
		{"zsh", "darwin", "/bin/zsh", "zsh", "export PATH="},
		{"bash", "linux", "/bin/bash", "bash", "export PATH="},
		{"fish", "linux", "/usr/local/bin/fish", "fish", "fish_add_path"},
		{"powershell", "windows", "", "powershell", "$env:Path"},
	}
	for _, tc := range shellCases {
		t.Run("shell_"+tc.name, func(t *testing.T) {
			mgr := paths.NewBinaryManager(
				paths.WithExecutablePathFn(func() (string, error) { return curBin, nil }),
				paths.WithGOOS(tc.goos),
			)
			env := map[string]string{
				"HOME":          tmp,
				"XDG_DATA_HOME": dataHome,
				"SHELL":         tc.shell,
				"PATH":          filepath.Join(tmp, "empty-path"),
			}
			st := mgr.InspectBinary("1.0.0", env)
			if st.StableExists {
				t.Fatalf("expected StableExists=false")
			}
			if st.InPath {
				t.Fatalf("expected InPath=false")
			}
			if st.StableDirInPath {
				t.Fatalf("expected StableDirInPath=false")
			}
			if st.PathShadowed {
				t.Fatalf("expected PathShadowed=false")
			}
			if !st.NeedsInstall {
				t.Fatalf("expected NeedsInstall=true")
			}
			if st.Shell != tc.wantShell {
				t.Fatalf("Shell = %q, want %q", st.Shell, tc.wantShell)
			}
			if st.PathGuidance == "" || !strings.Contains(st.PathGuidance, tc.wantHint) {
				t.Fatalf("PathGuidance = %q, want substring %q", st.PathGuidance, tc.wantHint)
			}
		})
	}

	// 2. True PATH shadowing: external dir before <DataDir>/bin in PATH (with stable binary present).
	if runtime.GOOS != "windows" {
		_, _ = makeMockBinary(t, stableDir, "agent-hud", "1.0.0")
		mgr := paths.NewBinaryManager(
			paths.WithExecutablePathFn(func() (string, error) { return curBin, nil }),
		)
		env := map[string]string{
			"HOME":          tmp,
			"XDG_DATA_HOME": dataHome,
			"SHELL":         "/bin/zsh",
			"PATH":          extDir + string(os.PathListSeparator) + stableDir,
		}
		st := mgr.InspectBinary("1.0.0", env)
		if !st.StableExists || !st.InPath || !st.StableDirInPath || !st.PathShadowed {
			t.Fatalf("expected StableExists/InPath/StableDirInPath/PathShadowed all true, got %+v", st)
		}
		if st.PathResolved != extBin {
			t.Fatalf("PathResolved = %q, want %q", st.PathResolved, extBin)
		}
	}

	// 3. Empty DataDir -> InstallToStable returns Action="failed".
	mgr := paths.NewBinaryManager(
		paths.WithExecutablePathFn(func() (string, error) { return curBin, nil }),
	)
	res, err := mgr.InstallToStable(context.Background(), "1.0.0", map[string]string{})
	if err == nil || res.Action != "failed" {
		t.Fatalf("empty DataDir InstallToStable = (%+v, %v), want Action=failed and error", res, err)
	}
	if paths.LifecycleDataLockPath(map[string]string{}) != "" {
		t.Fatalf("expected empty LifecycleDataLockPath for empty env")
	}
	if paths.LifecycleBinaryLockPath(map[string]string{}) != "" {
		t.Fatalf("expected empty LifecycleBinaryLockPath for empty env")
	}

	// 4. TryAcquireSharedLock allows multiple concurrent LOCK_SH, strictly excludes TryAcquireFileLock (LOCK_EX)
	// in both directions, and never unlinks the lock file.
	lockPath := filepath.Join(tmp, "locks", "lifecycle-data.flock")
	u1, ok1, err1 := paths.TryAcquireSharedLock(lockPath)
	if err1 != nil || !ok1 {
		t.Fatalf("first TryAcquireSharedLock failed: ok=%v err=%v", ok1, err1)
	}
	u2, ok2, err2 := paths.TryAcquireSharedLock(lockPath)
	if err2 != nil || !ok2 {
		t.Fatalf("second concurrent TryAcquireSharedLock failed: ok=%v err=%v", ok2, err2)
	}
	if _, okEx, errEx := paths.TryAcquireFileLock(lockPath); errEx != nil || okEx {
		t.Fatalf("TryAcquireFileLock succeeded while shared lock held: ok=%v err=%v", okEx, errEx)
	}
	u1()
	// Still held by u2!
	if _, okEx, errEx := paths.TryAcquireFileLock(lockPath); errEx != nil || okEx {
		t.Fatalf("TryAcquireFileLock succeeded while second shared lock still held: ok=%v err=%v", okEx, errEx)
	}
	u2()
	// Lock file must still exist (never unlinked).
	if _, err := os.Stat(lockPath); err != nil {
		t.Fatalf("shared lock file was unlinked on release: %v", err)
	}
	// Now exclusive lock succeeds, and blocks shared lock.
	uEx, okEx, errEx := paths.TryAcquireFileLock(lockPath)
	if errEx != nil || !okEx {
		t.Fatalf("TryAcquireFileLock failed after shared release: ok=%v err=%v", okEx, errEx)
	}
	if _, okSh, errSh := paths.TryAcquireSharedLock(lockPath); errSh != nil || okSh {
		t.Fatalf("TryAcquireSharedLock succeeded while exclusive lock held: ok=%v err=%v", okSh, errSh)
	}
	uEx()

	// 5. ProbePIDLiveness returns LockAlive for self and LockDead for a non-existent PID.
	if got := paths.ProbePIDLiveness(os.Getpid()); got != paths.LockAlive {
		t.Fatalf("ProbePIDLiveness(self) = %v, want LockAlive", got)
	}
	if got := paths.ProbePIDLiveness(99999999); got != paths.LockDead {
		t.Fatalf("ProbePIDLiveness(99999999) = %v, want LockDead", got)
	}
}

func TestInstallToStableAtomicCopyProvenanceRepoOverlapBootstrapAndTestBinarySkip(t *testing.T) {
	tmp := t.TempDir()
	dataHome := filepath.Join(tmp, "data")
	env := map[string]string{
		"HOME":          tmp,
		"XDG_DATA_HOME": dataHome,
		"SHELL":         "/bin/zsh",
		"PATH":          "/usr/bin:/bin",
	}
	binDir := filepath.Join(dataHome, "agent-hud", "bin")
	binName := "agent-hud"
	if runtime.GOOS == "windows" {
		binName = "agent-hud.exe"
	}
	stableBin := filepath.Join(binDir, binName)
	provPath := filepath.Join(binDir, ".agent-hud-managed.json")

	srcBin, v1Bytes := makeMockBinary(t, filepath.Join(tmp, "src"), binName, "1.0.0")
	mgr := paths.NewBinaryManager(paths.WithExecutablePathFn(func() (string, error) { return srcBin, nil }))

	// 1. First install -> Action="installed", SHA-256 matches .agent-hud-managed.json, mode 0755 on POSIX.
	res, err := mgr.InstallToStable(context.Background(), "1.0.0", env)
	if err != nil || res.Action != "installed" {
		t.Fatalf("first InstallToStable = (%+v, %v), want Action=installed", res, err)
	}
	gotBytes, err := os.ReadFile(stableBin)
	if err != nil {
		t.Fatal(err)
	}
	if sha256Hex(gotBytes) != sha256Hex(v1Bytes) {
		t.Fatalf("installed binary SHA mismatch")
	}
	if runtime.GOOS != "windows" {
		fi, err := os.Stat(stableBin)
		if err != nil {
			t.Fatal(err)
		}
		if fi.Mode().Perm()&0o111 == 0 {
			t.Fatalf("installed binary not executable: mode=%v", fi.Mode().Perm())
		}
		if fi.Mode().Perm() != 0o755 {
			t.Fatalf("installed binary mode = %o, want 0755", fi.Mode().Perm())
		}
	}
	assertProvenance := func(t *testing.T, pPath, wantName, wantSHA string) {
		t.Helper()
		raw, err := os.ReadFile(pPath)
		if err != nil {
			t.Fatalf("read provenance %s: %v", pPath, err)
		}
		var doc struct {
			SchemaVersion   int    `json:"schemaVersion"`
			BinaryName      string `json:"binaryName"`
			SHA256          string `json:"sha256"`
			InstalledAtUnix int64  `json:"installedAtUnix"`
		}
		if err := json.Unmarshal(raw, &doc); err != nil {
			t.Fatalf("unmarshal provenance: %v (%s)", err, string(raw))
		}
		if doc.SchemaVersion != 1 || doc.BinaryName != wantName || doc.SHA256 != wantSHA || doc.InstalledAtUnix <= 0 {
			t.Fatalf("unexpected provenance: %+v (want name=%s sha=%s)", doc, wantName, wantSHA)
		}
	}
	assertProvenance(t, provPath, binName, sha256Hex(v1Bytes))

	// 2. Second install with identical binary -> Action="up_to_date", zero write (mtime preserved).
	oldTime := time.Now().Add(-10 * time.Minute).Truncate(time.Second)
	if err := os.Chtimes(stableBin, oldTime, oldTime); err != nil {
		t.Fatal(err)
	}
	res2, err := mgr.InstallToStable(context.Background(), "1.0.0", env)
	if err != nil || res2.Action != "up_to_date" {
		t.Fatalf("second InstallToStable = (%+v, %v), want Action=up_to_date", res2, err)
	}
	fiAfter, err := os.Stat(stableBin)
	if err != nil {
		t.Fatal(err)
	}
	if !fiAfter.ModTime().Equal(oldTime) {
		t.Fatalf("up_to_date unexpectedly rewrote binary: mtime %v != %v", fiAfter.ModTime(), oldTime)
	}

	// 3. Updated binary -> Action="updated", provenance updated.
	v2Bytes := []byte("#!/bin/sh\necho \"agent-hud 1.0.1\"\n")
	if err := os.WriteFile(srcBin, v2Bytes, 0o755); err != nil {
		t.Fatal(err)
	}
	res3, err := mgr.InstallToStable(context.Background(), "1.0.1", env)
	if err != nil || res3.Action != "updated" {
		t.Fatalf("third InstallToStable = (%+v, %v), want Action=updated", res3, err)
	}
	assertProvenance(t, provPath, binName, sha256Hex(v2Bytes))

	// 4. Default .test binary path -> Action="skipped", Reason="test_binary", zero write.
	testEnv := map[string]string{
		"HOME":          tmp,
		"XDG_DATA_HOME": filepath.Join(tmp, "data-testbin"),
	}
	defaultMgr := paths.NewBinaryManager()
	resSkip, err := defaultMgr.InstallToStable(context.Background(), "1.0.0", testEnv)
	if err != nil || resSkip.Action != "skipped" || resSkip.Reason != "test_binary" {
		t.Fatalf("test binary InstallToStable = (%+v, %v), want skipped/test_binary", resSkip, err)
	}
	if _, err := os.Stat(filepath.Join(tmp, "data-testbin", "agent-hud", "bin", binName)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("test binary skip unexpectedly wrote file: err=%v", err)
	}

	// 5. Repo overlap dir (<DataDir> contains go.mod / .git / Makefile) -> unconditionally rejected
	// even if .agent-hud-managed.json already exists.
	for _, marker := range []string{"go.mod", ".git", "Makefile"} {
		t.Run("repo_overlap_"+marker, func(t *testing.T) {
			rHome := filepath.Join(tmp, "repo-"+strings.TrimPrefix(marker, "."))
			rDataDir := filepath.Join(rHome, "agent-hud")
			rBinDir := filepath.Join(rDataDir, "bin")
			if err := os.MkdirAll(rBinDir, 0o755); err != nil {
				t.Fatal(err)
			}
			if marker == ".git" {
				if err := os.MkdirAll(filepath.Join(rDataDir, ".git"), 0o755); err != nil {
					t.Fatal(err)
				}
			} else {
				if err := os.WriteFile(filepath.Join(rDataDir, marker), []byte("module test\n"), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.WriteFile(filepath.Join(rBinDir, ".agent-hud-managed.json"), []byte(`{"schemaVersion":1}`), 0o600); err != nil {
				t.Fatal(err)
			}
			if !paths.IsRepoOverlapDir(rDataDir) {
				t.Fatalf("IsRepoOverlapDir(%s) = false, want true", rDataDir)
			}
			rEnv := map[string]string{"XDG_DATA_HOME": rHome}
			rRes, rErr := mgr.InstallToStable(context.Background(), "1.0.0", rEnv)
			if rErr == nil || rRes.Action != "failed" {
				t.Fatalf("repo overlap InstallToStable = (%+v, %v), want failed", rRes, rErr)
			}
			if _, err := os.Stat(filepath.Join(rBinDir, binName)); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("repo overlap wrote binary: %v", err)
			}
		})
	}

	// 6. Exclusive lock on L1a (lifecycle-data.flock) or L1b (bin/lifecycle-binary.flock) -> ErrUninstallInProgress, zero write.
	for _, lockKind := range []string{"data", "binary"} {
		t.Run("locked_"+lockKind, func(t *testing.T) {
			lHome := filepath.Join(tmp, "locked-"+lockKind)
			lEnv := map[string]string{"XDG_DATA_HOME": lHome}
			var release func()
			if lockKind == "data" {
				lease, err := paths.AcquireDataExclusiveLease(lEnv)
				if err != nil {
					t.Fatalf("AcquireDataExclusiveLease: %v", err)
				}
				release = lease.Release
			} else {
				lp := paths.LifecycleBinaryLockPath(lEnv)
				u, ok, err := paths.TryAcquireFileLock(lp)
				if err != nil || !ok {
					t.Fatalf("TryAcquireFileLock(%s): ok=%v err=%v", lp, ok, err)
				}
				release = u
			}
			defer release()

			lRes, lErr := mgr.InstallToStable(context.Background(), "1.0.0", lEnv)
			if !errors.Is(lErr, port.ErrUninstallInProgress) || lRes.Action != "failed" {
				t.Fatalf("locked %s InstallToStable = (%+v, %v), want ErrUninstallInProgress", lockKind, lRes, lErr)
			}
			if _, err := os.Stat(filepath.Join(lHome, "agent-hud", "bin", binName)); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("locked %s wrote binary: %v", lockKind, err)
			}
		})
	}

	// 7. scripts/ensure-binary.sh across all 3 publish branches (npm bundled, tar.gz archive, direct binary),
	// lock mutual exclusion, and repo overlap rejection.
	if runtime.GOOS != "windows" {
		root := findRepoRootFromPaths(t)
		scriptPath := filepath.Join(root, "scripts", "ensure-binary.sh")
		shBinBytes := []byte("#!/bin/sh\necho \"agent-hud 9.8.7\"\n")
		shBinSHA := sha256Hex(shBinBytes)
		tarBytes := makeTarGz(t, map[string][]byte{"agent-hud": shBinBytes})
		tarSHA := sha256Hex(tarBytes)

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/agent-hud.tar.gz":
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write(tarBytes)
			case "/agent-hud":
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write(shBinBytes)
			default:
				http.NotFound(w, r)
			}
		}))
		defer srv.Close()

		npmArch := runtime.GOARCH
		if npmArch == "amd64" {
			npmArch = "x64"
		}
		fakeRepo := filepath.Join(tmp, "fake-npm-repo")
		npmDir := filepath.Join(fakeRepo, "node_modules", "@agent-hud", runtime.GOOS+"-"+npmArch, "bin")
		if err := os.MkdirAll(npmDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(npmDir, "agent-hud"), shBinBytes, 0o755); err != nil {
			t.Fatal(err)
		}

		branches := []struct {
			name     string
			extraEnv []string
		}{
			{
				name: "npm_bundled",
				extraEnv: []string{
					"AGENT_HUD_REPO_ROOT=" + fakeRepo,
					"AGENT_HUD_EXPECTED_SHA256=" + shBinSHA,
				},
			},
			{
				name: "archive_tar_gz",
				extraEnv: []string{
					"AGENT_HUD_REPO_ROOT=" + filepath.Join(tmp, "no-repo"),
					"AGENT_HUD_DOWNLOAD_URL=" + srv.URL + "/agent-hud.tar.gz",
					"AGENT_HUD_EXPECTED_ARCHIVE_SHA256=" + tarSHA,
					"AGENT_HUD_EXPECTED_SHA256=" + shBinSHA,
				},
			},
			{
				name: "direct_binary",
				extraEnv: []string{
					"AGENT_HUD_REPO_ROOT=" + filepath.Join(tmp, "no-repo"),
					"AGENT_HUD_DOWNLOAD_URL=" + srv.URL + "/agent-hud",
					"AGENT_HUD_EXPECTED_SHA256=" + shBinSHA,
				},
			},
		}
		for _, br := range branches {
			t.Run("ensure_binary_"+br.name, func(t *testing.T) {
				dd := filepath.Join(tmp, "sh-"+br.name, "agent-hud")
				cmd := exec.Command("sh", scriptPath)
				cmd.Env = append(os.Environ(),
					"AGENT_HUD_DATA_DIR="+dd,
					"AGENT_HUD_VERSION=9.8.7",
					"AGENT_HUD_MIRRORS=none",
				)
				cmd.Env = append(cmd.Env, br.extraEnv...)
				if out, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("ensure-binary.sh %s failed: %v\n%s", br.name, err, string(out))
				}
				assertProvenance(t, filepath.Join(dd, "bin", ".agent-hud-managed.json"), "agent-hud", shBinSHA)
				if _, err := os.Stat(filepath.Join(dd, "bin", "agent-hud.lock")); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("ensure-binary.sh %s left agent-hud.lock behind: %v", br.name, err)
				}
			})
		}

		t.Run("ensure_binary_rejects_repo_overlap", func(t *testing.T) {
			dd := filepath.Join(tmp, "sh-repo-overlap")
			if err := os.MkdirAll(dd, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dd, "go.mod"), []byte("module x\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command("sh", scriptPath)
			cmd.Env = append(os.Environ(),
				"AGENT_HUD_DATA_DIR="+dd,
				"AGENT_HUD_VERSION=9.8.7",
				"AGENT_HUD_REPO_ROOT="+fakeRepo,
				"AGENT_HUD_EXPECTED_SHA256="+shBinSHA,
			)
			if out, err := cmd.CombinedOutput(); err == nil {
				t.Fatalf("ensure-binary.sh unexpectedly succeeded on repo overlap dir:\n%s", string(out))
			}
		})

		t.Run("ensure_binary_respects_active_lock", func(t *testing.T) {
			dd := filepath.Join(tmp, "sh-locked", "agent-hud")
			lockFile := filepath.Join(dd, "bin", "agent-hud.lock")
			unlock, err := paths.AcquireFileLock(lockFile, time.Hour, time.Second)
			if err != nil {
				t.Fatal(err)
			}
			defer unlock()
			cmd := exec.Command("sh", scriptPath)
			cmd.Env = append(os.Environ(),
				"AGENT_HUD_DATA_DIR="+dd,
				"AGENT_HUD_VERSION=9.8.7",
				"AGENT_HUD_REPO_ROOT="+fakeRepo,
				"AGENT_HUD_EXPECTED_SHA256="+shBinSHA,
			)
			if out, err := cmd.CombinedOutput(); err == nil {
				t.Fatalf("ensure-binary.sh unexpectedly succeeded while agent-hud.lock held by live PID:\n%s", string(out))
			}
			if _, err := os.Stat(filepath.Join(dd, "bin", "agent-hud")); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("ensure-binary.sh wrote binary while locked: %v", err)
			}
		})
	}
}

func TestInspectBinary_PiAndDataDirAlignment(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX symlink alignment test")
	}
	tmp := t.TempDir()
	home := filepath.Join(tmp, "home")
	dataDir := filepath.Join(tmp, "data")
	localBin := filepath.Join(home, ".local", "bin")
	extDir := filepath.Join(tmp, "ext-bin")
	if err := os.MkdirAll(localBin, 0o755); err != nil {
		t.Fatal(err)
	}
	_, _ = makeMockBinary(t, extDir, "agent-hud", "0.9.0")

	pm := paths.NewPathManager(paths.WithPathGOOS("linux"), paths.WithDisallowRealWindowsRegistry())
	mgr := paths.NewBinaryManager(
		paths.WithGOOS("linux"),
		paths.WithBinaryPathConfigurator(pm),
	)

	// 1. stableExists == false -> pathShadowed MUST be false even if extDir and stableDir are in PATH.
	envNoStable := isolatedPathEnv(home, dataDir, map[string]string{
		"PATH": extDir + ":" + filepath.Join(dataDir, "bin") + ":" + localBin,
	})
	stNoStable := mgr.InspectBinary("2.0.2", envNoStable)
	if stNoStable.StableExists || stNoStable.PathShadowed {
		t.Fatalf("expected StableExists=false and PathShadowed=false, got %+v", stNoStable)
	}
	if stNoStable.PathConfigTargets == nil {
		t.Fatalf("expected non-nil PathConfigTargets")
	}

	// 2. When managed symlink is installed and ~/.local/bin is in PATH -> pathEffective=true && pathGuidance=="".
	_, _ = setupManagedStableBinary(t, dataDir, "linux", "2.0.2", "1111222233334444")
	envEffective := isolatedPathEnv(home, dataDir, map[string]string{
		"PATH": localBin + ":/usr/bin:/bin",
	})
	if rep, err := pm.InstallPath(context.Background(), envEffective, port.PathInstallOptions{}); err != nil || !rep.OK {
		t.Fatalf("InstallPath failed: (%+v, %v)", rep, err)
	}
	stEff := mgr.InspectBinary("2.0.2", envEffective)
	if !stEff.PathEffective || stEff.PathShadowed || stEff.PathGuidance != "" {
		t.Fatalf("expected PathEffective=true, PathShadowed=false, PathGuidance=\"\", got %+v", stEff)
	}
	if stEff.ManagedSymlinkStatus != "ok" || !stEff.PathConfigManaged {
		t.Fatalf("expected ManagedSymlinkStatus=ok & PathConfigManaged=true, got %+v", stEff)
	}
}

func TestInspectBinary_PublishLockAndInvalidatedGenWarningReadOnly(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX read-only warning test")
	}

	checkReadOnly := func(t *testing.T, name string, setup func(t *testing.T, binDir string), wantWarning bool) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			tmp := t.TempDir()
			home := filepath.Join(tmp, "home")
			dataDir := filepath.Join(tmp, "data")
			binDir := filepath.Join(dataDir, "bin")
			if err := os.MkdirAll(binDir, 0o700); err != nil {
				t.Fatal(err)
			}
			setup(t, binDir)

			beforeEntries, _ := os.ReadDir(binDir)
			pm := paths.NewPathManager(paths.WithPathGOOS("linux"), paths.WithDisallowRealWindowsRegistry())
			mgr := paths.NewBinaryManager(paths.WithGOOS("linux"), paths.WithBinaryPathConfigurator(pm))
			env := isolatedPathEnv(home, dataDir, nil)

			st := mgr.InspectBinary("2.0.2", env)
			if wantWarning && st.PublishLockWarning == "" {
				t.Fatalf("expected non-empty PublishLockWarning, got empty (status=%+v)", st)
			}
			if !wantWarning && st.PublishLockWarning != "" {
				t.Fatalf("expected empty PublishLockWarning, got %q", st.PublishLockWarning)
			}
			afterEntries, _ := os.ReadDir(binDir)
			if len(beforeEntries) != len(afterEntries) {
				t.Fatalf("InspectBinary modified binDir entries: before=%d after=%d", len(beforeEntries), len(afterEntries))
			}
		})
	}

	// Normal clean state -> zero false positive.
	checkReadOnly(t, "clean_no_warning", func(t *testing.T, binDir string) {
		_, _ = setupManagedStableBinary(t, filepath.Dir(binDir), "linux", "2.0.2", "1122334455667788")
	}, false)

	// Valid .agent-hud-gen-invalidated.json -> zero false positive.
	checkReadOnly(t, "valid_invalidated_gen_no_warning", func(t *testing.T, binDir string) {
		_ = os.WriteFile(filepath.Join(binDir, ".agent-hud-gen-invalidated.json"), []byte(`{"schemaVersion":1,"invalidatedPublishGenIds":["0123456789abcdef"]}`), 0o600)
	}, false)

	// 1a. 0-byte bin/agent-hud.lock (LockUnknown).
	checkReadOnly(t, "zero_byte_lock", func(t *testing.T, binDir string) {
		_ = os.WriteFile(filepath.Join(binDir, "agent-hud.lock"), nil, 0o600)
	}, true)

	// 1b. Truncated dead-PID token (LockUnknown).
	checkReadOnly(t, "truncated_dead_pid_lock", func(t *testing.T, binDir string) {
		_ = os.WriteFile(filepath.Join(binDir, "agent-hud.lock"), []byte("pid=99999999-modern-\n"), 0o600)
	}, true)

	// 1c. Symlink bin/agent-hud.lock (LockUnknown).
	checkReadOnly(t, "symlink_lock", func(t *testing.T, binDir string) {
		target := filepath.Join(t.TempDir(), "outside")
		_ = os.WriteFile(target, []byte("keep"), 0o600)
		_ = os.Symlink(target, filepath.Join(binDir, "agent-hud.lock"))
	}, true)

	// 1d. Directory bin/agent-hud.lock (LockUnknown).
	checkReadOnly(t, "dir_lock", func(t *testing.T, binDir string) {
		_ = os.MkdirAll(filepath.Join(binDir, "agent-hud.lock"), 0o700)
	}, true)

	// 2a. Legacy dead lock + open tx.
	checkReadOnly(t, "legacy_dead_lock_with_tx", func(t *testing.T, binDir string) {
		_ = os.WriteFile(filepath.Join(binDir, "agent-hud.lock"), []byte("pid=99999999\n"), 0o600)
		_ = os.WriteFile(filepath.Join(binDir, ".agent-hud-publish-tx.json"), []byte(`{"schemaVersion":1,"txId":"0123456789abcdef","state":"prepared","targetName":"agent-hud","tmpName":".agent-hud.upd.1700000000.99999999.abcd","newSha256":"`+strings.Repeat("a", 64)+`","newPublishGenId":"0123456789abcdef"}`), 0o600)
	}, true)

	// 2b. Corrupt tx (no lock).
	checkReadOnly(t, "corrupt_tx", func(t *testing.T, binDir string) {
		_ = os.WriteFile(filepath.Join(binDir, ".agent-hud-publish-tx.json"), []byte("{corrupt"), 0o600)
	}, true)

	// 3a. Corrupt .agent-hud-gen-invalidated.json with NO lock and NO tx.
	checkReadOnly(t, "corrupt_invalidated_gen_no_lock_no_tx", func(t *testing.T, binDir string) {
		_ = os.WriteFile(filepath.Join(binDir, ".agent-hud-gen-invalidated.json"), []byte("{not-json"), 0o600)
	}, true)

	// 3b. Symlink .agent-hud-gen-invalidated.json with NO lock and NO tx (target preserved untouched).
	t.Run("symlink_invalidated_gen_no_lock_no_tx", func(t *testing.T) {
		tmp := t.TempDir()
		home := filepath.Join(tmp, "home")
		dataDir := filepath.Join(tmp, "data")
		binDir := filepath.Join(dataDir, "bin")
		if err := os.MkdirAll(binDir, 0o700); err != nil {
			t.Fatal(err)
		}
		outside := filepath.Join(tmp, "outside-secret")
		if err := os.WriteFile(outside, []byte("untouched"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(outside, filepath.Join(binDir, ".agent-hud-gen-invalidated.json")); err != nil {
			t.Fatal(err)
		}
		pm := paths.NewPathManager(paths.WithPathGOOS("linux"), paths.WithDisallowRealWindowsRegistry())
		mgr := paths.NewBinaryManager(paths.WithGOOS("linux"), paths.WithBinaryPathConfigurator(pm))
		st := mgr.InspectBinary("2.0.2", isolatedPathEnv(home, dataDir, nil))
		if st.PublishLockWarning == "" {
			t.Fatalf("expected non-empty PublishLockWarning for symlink invalidated gen file")
		}
		raw, err := os.ReadFile(outside)
		if err != nil || string(raw) != "untouched" {
			t.Fatalf("symlink target was modified: %q %v", string(raw), err)
		}
	})
}
