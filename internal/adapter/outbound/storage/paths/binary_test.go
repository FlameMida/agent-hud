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
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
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

type txMatrixFile struct {
	SchemaVersion int            `json:"schemaVersion"`
	Cases         []txMatrixCase `json:"cases"`
}

type txMatrixCase struct {
	ID                   string            `json:"id"`
	GOOS                 string            `json:"goos"`
	RawTx                string            `json:"rawTx"`
	Tx                   *txMatrixTxSpec   `json:"tx"`
	Files                map[string]string `json:"files"`
	Meta                 *txMatrixMetaSpec `json:"meta"`
	InvalidatedGens      []string          `json:"invalidatedGens"`
	ExpectErr            bool              `json:"expectErr"`
	ExpectTarget         string            `json:"expectTarget"`
	ExpectMetaPublishGen string            `json:"expectMetaPublishGenId"`
	ExpectTmpAbsent      bool              `json:"expectTmpAbsent"`
	ExpectTxAbsent       bool              `json:"expectTxAbsent"`
}

type txMatrixTxSpec struct {
	TxID            string `json:"txId"`
	State           string `json:"state"`
	TargetName      string `json:"targetName"`
	OldName         string `json:"oldName"`
	TmpName         string `json:"tmpName"`
	OldSHA          string `json:"oldSha"`
	NewSHA          string `json:"newSha"`
	OldPublishGenID string `json:"oldPublishGenId"`
	NewPublishGenID string `json:"newPublishGenId"`
	NewVersion      string `json:"newVersion"`
}

type txMatrixMetaSpec struct {
	SHA          string `json:"sha"`
	PublishGenID string `json:"publishGenId"`
}

func TestPublishTx_FullRecoveryMatrixAntiDowngradeAndOldCleanup(t *testing.T) {
	root := findRepoRootFromPaths(t)
	matrixPath := filepath.Join(root, "scripts", "testdata", "publish_tx_matrix.json")
	matrixRaw, err := os.ReadFile(matrixPath)
	if err != nil {
		t.Fatalf("read matrix fixture: %v", err)
	}
	var matrix txMatrixFile
	if err := json.Unmarshal(matrixRaw, &matrix); err != nil {
		t.Fatalf("unmarshal matrix fixture: %v", err)
	}

	payloads := map[string][]byte{
		"OLD":   []byte("#!/bin/sh\necho \"agent-hud 2.0.2\"\n"),
		"NEW":   []byte("#!/bin/sh\necho \"agent-hud 2.0.3\"\n"),
		"SAME":  []byte("#!/bin/sh\necho \"agent-hud 2.0.2\"\n"),
		"OTHER": []byte("#!/bin/sh\necho \"third-party\"\n"),
	}
	shas := map[string]string{}
	for k, v := range payloads {
		shas[k] = sha256Hex(v)
	}
	gens := map[string]string{
		"G1": "1111111111111111",
		"G2": "2222222222222222",
	}
	resolveGen := func(s string) string {
		if g, ok := gens[s]; ok {
			return g
		}
		return s
	}
	resolveSHA := func(s string) string {
		if h, ok := shas[s]; ok {
			return h
		}
		return s
	}

	// 1. Drive ALL 5-state 14-row + fallback cases from shared publish_tx_matrix.json.
	for _, tc := range matrix.Cases {
		t.Run("matrix_"+tc.ID, func(t *testing.T) {
			binDir := filepath.Join(t.TempDir(), "bin")
			if err := os.MkdirAll(binDir, 0o700); err != nil {
				t.Fatal(err)
			}
			binName := "agent-hud"
			if tc.GOOS == "windows" {
				binName = "agent-hud.exe"
			}
			var oldName, tmpName string
			if tc.Tx != nil {
				oldName = tc.Tx.OldName
				tmpName = tc.Tx.TmpName
			}

			fileNames := map[string]string{
				"target": binName,
				"old":    oldName,
				"tmp":    tmpName,
			}
			for key, contentTok := range tc.Files {
				if contentTok == "ABSENT" {
					continue
				}
				fname := fileNames[key]
				if fname == "" {
					fname = key
				}
				if err := os.WriteFile(filepath.Join(binDir, fname), payloads[contentTok], 0o755); err != nil {
					t.Fatal(err)
				}
			}

			if tc.Meta != nil {
				metaObj := paths.ManagedBinaryMetadata{
					SchemaVersion:   1,
					BinaryName:      binName,
					SHA256:          resolveSHA(tc.Meta.SHA),
					InstalledAtUnix: 1700000000,
					PublishGenID:    resolveGen(tc.Meta.PublishGenID),
				}
				b, _ := json.Marshal(metaObj)
				if err := os.WriteFile(filepath.Join(binDir, ".agent-hud-managed.json"), append(b, '\n'), 0o600); err != nil {
					t.Fatal(err)
				}
			}

			if len(tc.InvalidatedGens) > 0 {
				var invList []string
				for _, g := range tc.InvalidatedGens {
					invList = append(invList, resolveGen(g))
				}
				b, _ := json.Marshal(map[string]any{
					"schemaVersion":            1,
					"invalidatedPublishGenIds": invList,
				})
				if err := os.WriteFile(filepath.Join(binDir, ".agent-hud-gen-invalidated.json"), append(b, '\n'), 0o600); err != nil {
					t.Fatal(err)
				}
			}

			txPath := filepath.Join(binDir, ".agent-hud-publish-tx.json")
			if tc.RawTx != "" {
				if err := os.WriteFile(txPath, []byte(tc.RawTx), 0o600); err != nil {
					t.Fatal(err)
				}
			} else if tc.Tx != nil {
				txObj := map[string]any{
					"schemaVersion":   1,
					"txId":            tc.Tx.TxID,
					"pid":             99999999,
					"state":           tc.Tx.State,
					"targetName":      tc.Tx.TargetName,
					"oldName":         tc.Tx.OldName,
					"tmpName":         tc.Tx.TmpName,
					"oldSha256":       resolveSHA(tc.Tx.OldSHA),
					"newSha256":       resolveSHA(tc.Tx.NewSHA),
					"oldPublishGenId": resolveGen(tc.Tx.OldPublishGenID),
					"newPublishGenId": resolveGen(tc.Tx.NewPublishGenID),
					"newVersion":      tc.Tx.NewVersion,
					"createdAtUnix":   1700000000,
				}
				b, _ := json.Marshal(txObj)
				if err := os.WriteFile(txPath, append(b, '\n'), 0o600); err != nil {
					t.Fatal(err)
				}
			}

			beforeEntries, _ := os.ReadDir(binDir)
			rErr := paths.RecoverInterruptedPublishTx(binDir, tc.GOOS)
			if tc.ExpectErr {
				if !errors.Is(rErr, paths.ErrUnrecoverablePublishTx) {
					t.Fatalf("expected ErrUnrecoverablePublishTx, got %v", rErr)
				}
				// Fail-closed: zero files deleted!
				afterEntries, _ := os.ReadDir(binDir)
				if len(beforeEntries) != len(afterEntries) {
					t.Fatalf("unrecoverable tx deleted files: before=%d after=%d", len(beforeEntries), len(afterEntries))
				}
				return
			}
			if rErr != nil {
				t.Fatalf("RecoverInterruptedPublishTx failed: %v", rErr)
			}

			if tc.ExpectTxAbsent {
				if _, err := os.Lstat(txPath); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("expected tx removed, err=%v", err)
				}
			}
			if tc.ExpectTmpAbsent && tmpName != "" {
				if _, err := os.Lstat(filepath.Join(binDir, tmpName)); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("expected tmp %s removed, err=%v", tmpName, err)
				}
			}
			targetPath := filepath.Join(binDir, binName)
			if tc.ExpectTarget == "ABSENT" {
				if _, err := os.Lstat(targetPath); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("expected target absent, err=%v", err)
				}
			} else if tc.ExpectTarget != "" {
				gotBytes, err := os.ReadFile(targetPath)
				if err != nil {
					t.Fatalf("read recovered target: %v", err)
				}
				if sha256Hex(gotBytes) != resolveSHA(tc.ExpectTarget) {
					t.Fatalf("recovered target sha mismatch")
				}
			}
			metaPath := filepath.Join(binDir, ".agent-hud-managed.json")
			if tc.ExpectMetaPublishGen == "ABSENT" {
				if _, err := os.Lstat(metaPath); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("expected metadata absent, err=%v", err)
				}
			} else {
				rawMeta, err := os.ReadFile(metaPath)
				if err != nil {
					t.Fatalf("read recovered metadata: %v", err)
				}
				var gotMeta paths.ManagedBinaryMetadata
				if err := json.Unmarshal(rawMeta, &gotMeta); err != nil {
					t.Fatal(err)
				}
				if gotMeta.PublishGenID != resolveGen(tc.ExpectMetaPublishGen) {
					t.Fatalf("recovered publishGenId = %q, want %q", gotMeta.PublishGenID, resolveGen(tc.ExpectMetaPublishGen))
				}
			}
		})
	}

	// 2. Unmanaged third-party file and symlink at stable slot -> fail-closed (even AGENT_HUD_FORCE=1), ZERO --version, ZERO tx, ZERO overwrite!
	t.Run("unmanaged_third_party_and_symlink_fail_closed_zero_exec", func(t *testing.T) {
		for _, force := range []string{"0", "1"} {
			tmp := t.TempDir()
			dataDir := filepath.Join(tmp, "data")
			binDir := filepath.Join(dataDir, "bin")
			_ = os.MkdirAll(binDir, 0o700)
			binName := "agent-hud"
			if runtime.GOOS == "windows" {
				binName = "agent-hud.exe"
			}
			stableBin := filepath.Join(binDir, binName)
			foreignBytes := []byte("#!/bin/sh\necho foreign\n")
			_ = os.WriteFile(stableBin, foreignBytes, 0o755)

			srcBin, _ := makeMockBinary(t, filepath.Join(tmp, "src"), binName, "2.0.3")
			versionProbeCalls := 0
			mgr := paths.NewBinaryManager(
				paths.WithExecutablePathFn(func() (string, error) { return srcBin, nil }),
				paths.WithVersionProbeFn(func(_ context.Context, _ string) (string, error) {
					versionProbeCalls++
					return "2.0.2", nil
				}),
			)
			env := isolatedPathEnv(tmp, dataDir, map[string]string{"AGENT_HUD_FORCE": force})
			res, err := mgr.InstallToStable(context.Background(), "2.0.3", env)
			if err == nil || res.Action != "failed" || res.Reason != "unmanaged_binary" {
				t.Fatalf("force=%s unmanaged InstallToStable = (%+v, %v), want failed/unmanaged_binary", force, res, err)
			}
			if versionProbeCalls != 0 {
				t.Fatalf("force=%s executed --version on unmanaged binary (%d calls)", force, versionProbeCalls)
			}
			if _, txErr := os.Lstat(filepath.Join(binDir, ".agent-hud-publish-tx.json")); !errors.Is(txErr, os.ErrNotExist) {
				t.Fatalf("force=%s wrote tx file for unmanaged binary", force)
			}
			got, _ := os.ReadFile(stableBin)
			if !bytes.Equal(got, foreignBytes) {
				t.Fatalf("force=%s overwrote foreign binary!", force)
			}
		}
	})

	// 3. Anti-downgrade (2.0.3 preserved over 2.0.2) & forced same-SHA republish rotates 16-hex publishGenId.
	t.Run("anti_downgrade_and_forced_same_sha_publish_gen_rotation", func(t *testing.T) {
		tmp := t.TempDir()
		dataDir := filepath.Join(tmp, "data")
		binName := "agent-hud"
		if runtime.GOOS == "windows" {
			binName = "agent-hud.exe"
		}
		v3Bin, v3Bytes := makeMockBinary(t, filepath.Join(tmp, "v3"), binName, "2.0.3")
		v2Bin, _ := makeMockBinary(t, filepath.Join(tmp, "v2"), binName, "2.0.2")
		env := isolatedPathEnv(tmp, dataDir, nil)

		mgrV3 := paths.NewBinaryManager(
			paths.WithExecutablePathFn(func() (string, error) { return v3Bin, nil }),
			paths.WithVersionProbeFn(func(_ context.Context, _ string) (string, error) { return "2.0.3", nil }),
		)
		res1, err := mgrV3.InstallToStable(context.Background(), "2.0.3", env)
		if err != nil || res1.Action != "installed" {
			t.Fatalf("install v3 = (%+v, %v)", res1, err)
		}
		readPubGen := func() string {
			raw, err := os.ReadFile(filepath.Join(dataDir, "bin", ".agent-hud-managed.json"))
			if err != nil {
				t.Fatal(err)
			}
			var meta paths.ManagedBinaryMetadata
			_ = json.Unmarshal(raw, &meta)
			return meta.PublishGenID
		}
		gen1 := readPubGen()
		if len(gen1) != 16 {
			t.Fatalf("expected 16-hex publishGenId, got %q", gen1)
		}

		// Downgrade attempt from 2.0.2 -> up_to_date (newer_stable_preserved).
		mgrV2 := paths.NewBinaryManager(
			paths.WithExecutablePathFn(func() (string, error) { return v2Bin, nil }),
			paths.WithVersionProbeFn(func(_ context.Context, _ string) (string, error) { return "2.0.3", nil }),
		)
		resDown, err := mgrV2.InstallToStable(context.Background(), "2.0.2", env)
		if err != nil || resDown.Action != "up_to_date" || resDown.Reason != "newer_stable_preserved" {
			t.Fatalf("downgrade attempt = (%+v, %v), want up_to_date/newer_stable_preserved", resDown, err)
		}
		if got, _ := os.ReadFile(filepath.Join(dataDir, "bin", binName)); !bytes.Equal(got, v3Bytes) {
			t.Fatalf("2.0.3 binary was overwritten by 2.0.2")
		}

		// Forced same-SHA republish rotates publishGenId!
		forceEnv := isolatedPathEnv(tmp, dataDir, map[string]string{"AGENT_HUD_FORCE": "1"})
		resForce, err := mgrV3.InstallToStable(context.Background(), "2.0.3", forceEnv)
		if err != nil || resForce.Action != "updated" {
			t.Fatalf("forced same-SHA republish = (%+v, %v)", resForce, err)
		}
		gen2 := readPubGen()
		if len(gen2) != 16 || gen2 == gen1 {
			t.Fatalf("expected rotated 16-hex publishGenId on forced republish: old=%q new=%q", gen1, gen2)
		}
	})

	// 4. Synchronous rename-in failure on Windows writes rollback_pending and restores old; CleanupStaleOldBinaries guards.
	t.Run("windows_rename_failure_rollback_and_old_cleanup_guards", func(t *testing.T) {
		tmp := t.TempDir()
		dataDir := filepath.Join(tmp, "data")
		binDir := filepath.Join(dataDir, "bin")
		_, _ = setupManagedStableBinary(t, dataDir, "windows", "2.0.2", "1111111111111111")
		oldBytes, _ := os.ReadFile(filepath.Join(binDir, "agent-hud.exe"))
		newBin, _ := makeMockBinary(t, filepath.Join(tmp, "new"), "agent-hud.exe", "2.0.3")

		renameCalls := 0
		mgr := paths.NewBinaryManager(
			paths.WithGOOS("windows"),
			paths.WithExecutablePathFn(func() (string, error) { return newBin, nil }),
			paths.WithVersionProbeFn(func(_ context.Context, _ string) (string, error) { return "2.0.2", nil }),
			paths.WithRenameFn(func(oldpath, newpath string) error {
				renameCalls++
				if renameCalls == 2 {
					// Fail moving tmp -> target after target -> old succeeded!
					return errors.New("simulated Windows AV lock on rename-in")
				}
				return os.Rename(oldpath, newpath)
			}),
		)
		env := isolatedPathEnv(tmp, dataDir, nil)
		res, err := mgr.InstallToStable(context.Background(), "2.0.3", env)
		if err == nil || res.Action != "failed" {
			t.Fatalf("expected failed install on rename-in error, got (%+v, %v)", res, err)
		}
		// Target MUST have been restored to oldBytes and tx cleaned up!
		got, err := os.ReadFile(filepath.Join(binDir, "agent-hud.exe"))
		if err != nil || !bytes.Equal(got, oldBytes) {
			t.Fatalf("target binary not restored after rename-in failure: err=%v", err)
		}
		if _, err := os.Lstat(filepath.Join(binDir, ".agent-hud-publish-tx.json")); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("expected tx cleaned up after synchronous rollback, err=%v", err)
		}

		// CleanupStaleOldBinaries MUST NOT remove .old when tx is open or stable binary is missing.
		oldFile := filepath.Join(binDir, ".agent-hud.old.1700000000.99999999.abcd.exe")
		_ = os.WriteFile(oldFile, []byte("old-exe"), 0o755)
		_ = os.WriteFile(filepath.Join(binDir, ".agent-hud-publish-tx.json"), []byte("{corrupt"), 0o600)
		if _, cErr := mgr.CleanupStaleOldBinaries(env); cErr == nil {
			t.Fatalf("expected CleanupStaleOldBinaries to fail on corrupt tx")
		}
		if _, err := os.Lstat(oldFile); err != nil {
			t.Fatalf("CleanupStaleOldBinaries deleted .old despite corrupt tx!")
		}
		_ = os.Remove(filepath.Join(binDir, ".agent-hud-publish-tx.json"))

		// Stable binary missing -> MUST NOT delete .old!
		_ = os.Remove(filepath.Join(binDir, "agent-hud.exe"))
		removed, cErr := mgr.CleanupStaleOldBinaries(env)
		if cErr != nil || len(removed) != 0 {
			t.Fatalf("expected 0 removed when stable missing, got removed=%v err=%v", removed, cErr)
		}
		if _, err := os.Lstat(oldFile); err != nil {
			t.Fatalf("CleanupStaleOldBinaries deleted .old despite missing stable binary!")
		}

		// Restore stable binary matching provenance -> dead PID .old IS cleaned!
		_ = os.WriteFile(filepath.Join(binDir, "agent-hud.exe"), oldBytes, 0o755)
		removed2, cErr2 := mgr.CleanupStaleOldBinaries(env)
		if cErr2 != nil || len(removed2) != 1 {
			t.Fatalf("expected 1 dead .old removed, got removed=%v err=%v", removed2, cErr2)
		}
	})

	// 5. Strict lock protocol: dual reclaimer concurrency, LockUnknown vectors, dir/symlink targets,
	//    dual-barrier legacy interleaving, legacy dead lock + open tx, C8a 4-point upgrade crash recovery,
	//    corrupt invalidated-gen blocking, fresh install Step 0, and 64 KiB symmetric write capacity guard!
	t.Run("publish_lock_protocol_barriers_invalidated_gen_and_64kib_guard", func(t *testing.T) {
		// (a) Strict token vectors & dir/symlink targets -> ErrPublishLockUnverifiable, zero deletion, zero outside writes.
		for _, tc := range []struct {
			name  string
			setup func(t *testing.T, binDir, outside string)
		}{
			{"zero_byte", func(t *testing.T, binDir, _ string) {
				_ = os.WriteFile(filepath.Join(binDir, "agent-hud.lock"), nil, 0o600)
			}},
			{"truncated_modern_dash", func(t *testing.T, binDir, _ string) {
				_ = os.WriteFile(filepath.Join(binDir, "agent-hud.lock"), []byte("pid=99999999-modern-\n"), 0o600)
			}},
			{"truncated_modern_ts", func(t *testing.T, binDir, _ string) {
				_ = os.WriteFile(filepath.Join(binDir, "agent-hud.lock"), []byte("pid=99999999-modern-1700000000\n"), 0o600)
			}},
			{"invalid_suffix", func(t *testing.T, binDir, _ string) {
				_ = os.WriteFile(filepath.Join(binDir, "agent-hud.lock"), []byte("pid=99999999-invalid\n"), 0o600)
			}},
			{"missing_newline", func(t *testing.T, binDir, _ string) {
				_ = os.WriteFile(filepath.Join(binDir, "agent-hud.lock"), []byte("pid=99999999"), 0o600)
			}},
			{"real_dir", func(t *testing.T, binDir, _ string) {
				_ = os.MkdirAll(filepath.Join(binDir, "agent-hud.lock"), 0o700)
			}},
			{"symlink_to_outside_dir", func(t *testing.T, binDir, outside string) {
				if runtime.GOOS == "windows" {
					t.Skip("POSIX symlink test")
				}
				_ = os.Symlink(outside, filepath.Join(binDir, "agent-hud.lock"))
			}},
		} {
			t.Run("lock_unknown_"+tc.name, func(t *testing.T) {
				tmp := t.TempDir()
				binDir := filepath.Join(tmp, "bin")
				outside := filepath.Join(tmp, "outside-dir")
				_ = os.MkdirAll(binDir, 0o700)
				_ = os.MkdirAll(outside, 0o700)
				tc.setup(t, binDir, outside)

				_, err := paths.AcquirePublishLock(binDir, 25*time.Millisecond)
				if !errors.Is(err, paths.ErrPublishLockUnverifiable) {
					t.Fatalf("expected ErrPublishLockUnverifiable, got %v", err)
				}
				if _, lErr := os.Lstat(filepath.Join(binDir, "agent-hud.lock")); lErr != nil {
					t.Fatalf("LockUnknown lock was removed!")
				}
				outEnts, _ := os.ReadDir(outside)
				if len(outEnts) != 0 {
					t.Fatalf("wrote files outside binDir: %v", outEnts)
				}
			})
		}

		// (b) Live legacy lock -> ErrPublishLockBusy; modern lock blocks legacy O_CREATE|O_EXCL.
		t.Run("bidirectional_mutual_exclusion", func(t *testing.T) {
			binDir := filepath.Join(t.TempDir(), "bin")
			_ = os.MkdirAll(binDir, 0o700)
			lockPath := filepath.Join(binDir, "agent-hud.lock")
			_ = os.WriteFile(lockPath, []byte("pid="+strings.TrimSpace(strconv.Itoa(os.Getpid()))+"\n"), 0o600)
			if _, err := paths.AcquirePublishLock(binDir, 25*time.Millisecond); !errors.Is(err, paths.ErrPublishLockBusy) {
				t.Fatalf("expected ErrPublishLockBusy for live legacy lock, got %v", err)
			}
			_ = os.Remove(lockPath)

			unlock, err := paths.AcquirePublishLock(binDir, time.Second)
			if err != nil {
				t.Fatalf("AcquirePublishLock failed: %v", err)
			}
			// Legacy protocol O_CREATE|O_EXCL MUST fail with EEXIST!
			if f, oErr := os.OpenFile(lockPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600); oErr == nil {
				_ = f.Close()
				unlock()
				t.Fatalf("legacy O_CREATE|O_EXCL succeeded while modern lock held!")
			}
			unlock()
			if _, lErr := os.Lstat(lockPath); !errors.Is(lErr, os.ErrNotExist) {
				t.Fatalf("modern lock left bin/agent-hud.lock behind after release")
			}
		})

		// (c) Dual-barrier deterministic interleaving (Barrier 1: zero overwrite of legacy (H2,""); Barrier 2: zero delete of live lock).
		t.Run("dual_barrier_legacy_interleaving", func(t *testing.T) {
			// Barrier 1
			tmp1 := t.TempDir()
			data1 := filepath.Join(tmp1, "data")
			binDir1 := filepath.Join(data1, "bin")
			_, _ = setupManagedStableBinary(t, data1, runtime.GOOS, "2.0.2", "1111111111111111")
			lockPath1 := filepath.Join(binDir1, "agent-hud.lock")
			_ = os.WriteFile(lockPath1, []byte("pid=99999999\n"), 0o600)
			h2Meta := `{"schemaVersion":1,"binaryName":"` + binNameForRuntime() + `","sha256":"` + strings.Repeat("b", 64) + `","installedAtUnix":1700000100}` + "\n"

			_, err1 := paths.AcquirePublishLockWithHooks(binDir1, 30*time.Millisecond, paths.PublishLockHooks{
				BeforeInvalidateWrite: func() {
					// Concurrent legacy publisher reclaims dead lock, writes (H2, ""), and holds a live lock!
					_ = os.Remove(lockPath1)
					_ = os.WriteFile(lockPath1, []byte("pid="+strconv.Itoa(os.Getpid())+"\n"), 0o600)
					_ = os.WriteFile(filepath.Join(binDir1, ".agent-hud-managed.json"), []byte(h2Meta), 0o600)
				},
			})
			if !errors.Is(err1, paths.ErrPublishLockBusy) {
				t.Fatalf("Barrier 1 expected ErrPublishLockBusy, got %v", err1)
			}
			gotMeta1, _ := os.ReadFile(filepath.Join(binDir1, ".agent-hud-managed.json"))
			if string(gotMeta1) != h2Meta {
				t.Fatalf("Barrier 1 overwrote concurrent legacy .agent-hud-managed.json: got %s", string(gotMeta1))
			}

			// Barrier 2
			tmp2 := t.TempDir()
			data2 := filepath.Join(tmp2, "data")
			binDir2 := filepath.Join(data2, "bin")
			_, _ = setupManagedStableBinary(t, data2, runtime.GOOS, "2.0.2", "1111111111111111")
			lockPath2 := filepath.Join(binDir2, "agent-hud.lock")
			_ = os.WriteFile(lockPath2, []byte("pid=99999999\n"), 0o600)
			liveTok := "pid=" + strconv.Itoa(os.Getpid()) + "\n"

			_, err2 := paths.AcquirePublishLockWithHooks(binDir2, 30*time.Millisecond, paths.PublishLockHooks{
				BeforeRemoveDeadLock: func() {
					_ = os.Remove(lockPath2)
					_ = os.WriteFile(lockPath2, []byte(liveTok), 0o600)
				},
			})
			if !errors.Is(err2, paths.ErrPublishLockBusy) {
				t.Fatalf("Barrier 2 expected ErrPublishLockBusy, got %v", err2)
			}
			gotLock2, rErr := os.ReadFile(lockPath2)
			if rErr != nil || string(gotLock2) != liveTok {
				t.Fatalf("Barrier 2 deleted or modified legacy live lock: content=%q err=%v", string(gotLock2), rErr)
			}
		})

		// (d) Legacy dead lock + open tx -> ErrUnrecoverablePublishTx AND G1 persisted to .agent-hud-gen-invalidated.json!
		t.Run("legacy_dead_lock_with_open_tx_invalidates_G1_and_fails_closed", func(t *testing.T) {
			tmp := t.TempDir()
			dataDir := filepath.Join(tmp, "data")
			binDir := filepath.Join(dataDir, "bin")
			_, shaOld := setupManagedStableBinary(t, dataDir, "linux", "2.0.2", "1111111111111111")
			_ = os.WriteFile(filepath.Join(binDir, "agent-hud.lock"), []byte("pid=99999999\n"), 0o600)
			txObj := map[string]any{
				"schemaVersion":   1,
				"txId":            "aaaaaaaaaaaaaaaa",
				"pid":             99999999,
				"state":           "rollback_pending",
				"targetName":      "agent-hud",
				"oldName":         "",
				"tmpName":         ".agent-hud.upd.1700000000.99999999.a001",
				"oldSha256":       shaOld,
				"newSha256":       shaOld,
				"oldPublishGenId": "1111111111111111",
				"newPublishGenId": "2222222222222222",
				"newVersion":      "2.0.2",
				"createdAtUnix":   1700000000,
			}
			b, _ := json.Marshal(txObj)
			_ = os.WriteFile(filepath.Join(binDir, ".agent-hud-publish-tx.json"), b, 0o600)

			if _, err := paths.AcquirePublishLock(binDir, 50*time.Millisecond); !errors.Is(err, paths.ErrUnrecoverablePublishTx) {
				t.Fatalf("expected ErrUnrecoverablePublishTx, got %v", err)
			}
			invRaw, err := os.ReadFile(filepath.Join(binDir, ".agent-hud-gen-invalidated.json"))
			if err != nil || !strings.Contains(string(invRaw), "1111111111111111") {
				t.Fatalf("expected G1 recorded in .agent-hud-gen-invalidated.json, got %q err=%v", string(invRaw), err)
			}
			if _, err := os.Lstat(filepath.Join(binDir, "agent-hud.lock")); err != nil {
				t.Fatalf("legacy dead lock with open tx must NOT be deleted")
			}
		})

		// (e) C8a invalidated gen modern normal upgrade 4 crash points + recovery convergence without re-granting G1!
		t.Run("c8a_invalidated_gen_upgrade_4_crash_points", func(t *testing.T) {
			if runtime.GOOS == "windows" {
				t.Skip("POSIX crash-point upgrade test")
			}
			for _, stopAt := range []string{"after_normalize", "after_prepared", "after_rename", "after_provenance"} {
				t.Run(stopAt, func(t *testing.T) {
					tmp := t.TempDir()
					dataDir := filepath.Join(tmp, "data")
					binDir := filepath.Join(dataDir, "bin")
					_, _ = setupManagedStableBinary(t, dataDir, "linux", "2.0.2", "1111111111111111")
					_ = os.WriteFile(filepath.Join(binDir, ".agent-hud-gen-invalidated.json"),
						[]byte(`{"schemaVersion":1,"invalidatedPublishGenIds":["1111111111111111"]}`+"\n"), 0o600)

					v3Bin, v3Bytes := makeMockBinary(t, filepath.Join(tmp, "v3"), "agent-hud", "2.0.3")
					env := isolatedPathEnv(tmp, dataDir, nil)

					crashMgr := paths.NewBinaryManager(
						paths.WithGOOS("linux"),
						paths.WithExecutablePathFn(func() (string, error) { return v3Bin, nil }),
						paths.WithVersionProbeFn(func(_ context.Context, _ string) (string, error) { return "2.0.2", nil }),
						paths.WithTxCrashPoint(stopAt),
					)
					if _, err := crashMgr.InstallToStable(context.Background(), "2.0.3", env); err == nil {
						t.Fatalf("expected injected crash error at %s", stopAt)
					}

					// Recover and verify G1 is NEVER re-granted!
					if err := paths.RecoverInterruptedPublishTx(binDir, "linux"); err != nil {
						t.Fatalf("recovery after crash %s failed: %v", stopAt, err)
					}
					rawMeta, _ := os.ReadFile(filepath.Join(binDir, ".agent-hud-managed.json"))
					var meta paths.ManagedBinaryMetadata
					_ = json.Unmarshal(rawMeta, &meta)
					if meta.PublishGenID == "1111111111111111" {
						t.Fatalf("recovery at %s re-granted invalidated G1!", stopAt)
					}

					// Subsequent clean install MUST succeed cleanly!
					cleanMgr := paths.NewBinaryManager(
						paths.WithGOOS("linux"),
						paths.WithExecutablePathFn(func() (string, error) { return v3Bin, nil }),
						paths.WithVersionProbeFn(func(_ context.Context, _ string) (string, error) { return "2.0.2", nil }),
					)
					res, err := cleanMgr.InstallToStable(context.Background(), "2.0.3", env)
					if err != nil || (res.Action != "updated" && res.Action != "up_to_date") {
						t.Fatalf("follow-up install after %s failed: (%+v, %v)", stopAt, res, err)
					}
					gotBin, _ := os.ReadFile(filepath.Join(binDir, "agent-hud"))
					if !bytes.Equal(gotBin, v3Bytes) {
						t.Fatalf("binary content mismatch after %s follow-up", stopAt)
					}
				})
			}
		})

		// (f) Corrupt or symlink .agent-hud-gen-invalidated.json with NO tx & NO lock blocks Recover & InstallToStable!
		t.Run("corrupt_invalidated_gen_blocks_even_without_tx_or_lock", func(t *testing.T) {
			tmp := t.TempDir()
			dataDir := filepath.Join(tmp, "data")
			binDir := filepath.Join(dataDir, "bin")
			_ = os.MkdirAll(binDir, 0o700)
			_ = os.WriteFile(filepath.Join(binDir, ".agent-hud-gen-invalidated.json"), []byte("{corrupt"), 0o600)
			if err := paths.RecoverInterruptedPublishTx(binDir, runtime.GOOS); !errors.Is(err, paths.ErrUnrecoverablePublishTx) {
				t.Fatalf("expected ErrUnrecoverablePublishTx for corrupt invalidated-gen, got %v", err)
			}
			srcBin, _ := makeMockBinary(t, filepath.Join(tmp, "src"), binNameForRuntime(), "2.0.3")
			mgr := paths.NewBinaryManager(paths.WithExecutablePathFn(func() (string, error) { return srcBin, nil }))
			res, err := mgr.InstallToStable(context.Background(), "2.0.3", isolatedPathEnv(tmp, dataDir, nil))
			if !errors.Is(err, paths.ErrUnrecoverablePublishTx) || res.Action != "failed" {
				t.Fatalf("InstallToStable must fail closed on corrupt invalidated-gen, got (%+v, %v)", res, err)
			}
		})

		// (g) Fresh install Step 0 with leftover .agent-hud-managed.json (valid managed dangling cleaned; corrupt/symlink rejected).
		t.Run("fresh_install_step0_dangling_provenance", func(t *testing.T) {
			if runtime.GOOS == "windows" {
				t.Skip("POSIX fresh install Step 0 test")
			}
			// Valid dangling provenance -> cleaned before prepared; crash at prepared & after rename both converge!
			for _, stopAt := range []string{"after_prepared", "after_rename"} {
				tmp := t.TempDir()
				dataDir := filepath.Join(tmp, "data")
				binDir := filepath.Join(dataDir, "bin")
				_ = os.MkdirAll(binDir, 0o700)
				_ = os.WriteFile(filepath.Join(binDir, ".agent-hud-managed.json"),
					[]byte(`{"schemaVersion":1,"binaryName":"agent-hud","sha256":"`+strings.Repeat("a", 64)+`","installedAtUnix":1700000000,"publishGenId":"1111111111111111"}`+"\n"), 0o600)
				srcBin, _ := makeMockBinary(t, filepath.Join(tmp, "src"), "agent-hud", "2.0.3")
				mgr := paths.NewBinaryManager(
					paths.WithGOOS("linux"),
					paths.WithExecutablePathFn(func() (string, error) { return srcBin, nil }),
					paths.WithTxCrashPoint(stopAt),
				)
				if _, err := mgr.InstallToStable(context.Background(), "2.0.3", isolatedPathEnv(tmp, dataDir, nil)); err == nil {
					t.Fatalf("expected crash at %s", stopAt)
				}
				if err := paths.RecoverInterruptedPublishTx(binDir, "linux"); err != nil {
					t.Fatalf("fresh install dangling recovery at %s failed: %v", stopAt, err)
				}
			}

			// Corrupt or symlink dangling .agent-hud-managed.json -> fail closed zero tx written!
			for _, kind := range []string{"corrupt", "symlink"} {
				tmp := t.TempDir()
				dataDir := filepath.Join(tmp, "data")
				binDir := filepath.Join(dataDir, "bin")
				_ = os.MkdirAll(binDir, 0o700)
				metaPath := filepath.Join(binDir, ".agent-hud-managed.json")
				if kind == "corrupt" {
					_ = os.WriteFile(metaPath, []byte("{bad"), 0o600)
				} else {
					ext := filepath.Join(tmp, "ext")
					_ = os.WriteFile(ext, []byte("keep"), 0o600)
					_ = os.Symlink(ext, metaPath)
				}
				srcBin, _ := makeMockBinary(t, filepath.Join(tmp, "src"), "agent-hud", "2.0.3")
				mgr := paths.NewBinaryManager(
					paths.WithGOOS("linux"),
					paths.WithExecutablePathFn(func() (string, error) { return srcBin, nil }),
				)
				res, err := mgr.InstallToStable(context.Background(), "2.0.3", isolatedPathEnv(tmp, dataDir, nil))
				if !errors.Is(err, paths.ErrUnrecoverablePublishTx) || res.Action != "failed" {
					t.Fatalf("dangling %s must fail closed, got (%+v, %v)", kind, res, err)
				}
				if _, txErr := os.Lstat(filepath.Join(binDir, ".agent-hud-publish-tx.json")); !errors.Is(txErr, os.ErrNotExist) {
					t.Fatalf("dangling %s wrote tx file", kind)
				}
			}
		})

		// (h) 64 KiB symmetric write capacity guard (3,446 unique OK; dup at 3,446 OK; 3,447 overflows > 65536 fail-closed!).
		t.Run("invalidated_gen_64kib_symmetric_capacity_guard", func(t *testing.T) {
			tmp := t.TempDir()
			dataDir := filepath.Join(tmp, "data")
			binDir := filepath.Join(dataDir, "bin")
			_, _ = setupManagedStableBinary(t, dataDir, runtime.GOOS, "2.0.2", "0000000000000001")

			// Pre-populate 3,445 unique 16-hex IDs.
			ids := make([]string, 3445)
			for i := 0; i < 3445; i++ {
				ids[i] = fmt.Sprintf("%016x", i+10)
			}
			invPath := filepath.Join(binDir, ".agent-hud-gen-invalidated.json")
			seedRaw, _ := json.Marshal(map[string]any{
				"schemaVersion":            1,
				"invalidatedPublishGenIds": ids,
			})
			_ = os.WriteFile(invPath, append(seedRaw, '\n'), 0o600)

			// Reclaiming dead legacy lock adds 1 more ID ("0000000000000001") -> 3,446 unique IDs (65,523 <= 65,536 bytes): SUCCEEDS!
			_ = os.WriteFile(filepath.Join(binDir, "agent-hud.lock"), []byte("pid=99999999\n"), 0o600)
			u1, err1 := paths.AcquirePublishLock(binDir, time.Second)
			if err1 != nil {
				t.Fatalf("3446th unique ID should fit within 64 KiB, got err=%v", err1)
			}
			u1()
			fi3446, _ := os.Stat(invPath)
			if fi3446.Size() > 65536 {
				t.Fatalf("3446 IDs exceeded 64 KiB: size=%d", fi3446.Size())
			}

			// Duplicate ID ("0000000000000001") at 3,446 -> deduplicates without growing: SUCCEEDS!
			_ = os.WriteFile(filepath.Join(binDir, "agent-hud.lock"), []byte("pid=99999999\n"), 0o600)
			u2, err2 := paths.AcquirePublishLock(binDir, time.Second)
			if err2 != nil {
				t.Fatalf("duplicate ID at 3446 should succeed, got err=%v", err2)
			}
			u2()

			// Adding 3,447th unique ID ("ffffffffffffffff") -> > 65,536 bytes: MUST fail closed, preserve original 3,446 file & legacy dead lock!
			before3447, _ := os.ReadFile(invPath)
			_, _ = setupManagedStableBinary(t, dataDir, runtime.GOOS, "2.0.2", "ffffffffffffffff")
			_ = os.WriteFile(filepath.Join(binDir, "agent-hud.lock"), []byte("pid=99999999\n"), 0o600)
			if _, err3 := paths.AcquirePublishLock(binDir, 50*time.Millisecond); !errors.Is(err3, paths.ErrUnrecoverablePublishTx) {
				t.Fatalf("3447th unique ID expected ErrUnrecoverablePublishTx, got %v", err3)
			}
			after3447, _ := os.ReadFile(invPath)
			if !bytes.Equal(before3447, after3447) {
				t.Fatalf("overflow altered original valid 3446-entry file!")
			}
			if _, lErr := os.Lstat(filepath.Join(binDir, "agent-hud.lock")); lErr != nil {
				t.Fatalf("overflow deleted legacy dead lock!")
			}
		})
	})
}

func binNameForRuntime() string {
	if runtime.GOOS == "windows" {
		return "agent-hud.exe"
	}
	return "agent-hud"
}

func TestInspectBinary_DetectsOldMovedMissingOldName(t *testing.T) {
	tmp := t.TempDir()
	dd := filepath.Join(tmp, "data")
	binDir := filepath.Join(dd, "bin")
	_ = os.MkdirAll(binDir, 0o700)

	// state="old_moved" with empty oldName & oldSha256 is rejected by validatePublishTxFields
	// and MUST ALSO surface PublishLockWarning in InspectBinary (no validation drift!).
	txJSON := `{"schemaVersion":1,"txId":"0123456789abcdef","pid":99999999,"state":"old_moved","targetName":"agent-hud.exe","oldName":"","tmpName":".agent-hud.upd.1700000000.99999999.abcd.exe","oldSha256":"","newSha256":"` + strings.Repeat("a", 64) + `","newPublishGenId":"fedcba9876543210","newVersion":"2.0.3","createdAtUnix":1700000000}`
	if err := os.WriteFile(filepath.Join(binDir, ".agent-hud-publish-tx.json"), []byte(txJSON), 0o600); err != nil {
		t.Fatal(err)
	}

	pm := paths.NewPathManager(
		paths.WithPathGOOS("windows"),
		paths.WithWinEnvPathStore(paths.NewMemoryWinEnvPathStore("", paths.WinRegExpandSZ)),
		paths.WithDisallowRealWindowsRegistry(),
	)
	bm := paths.NewBinaryManager(paths.WithGOOS("windows"), paths.WithBinaryPathConfigurator(pm))
	env := map[string]string{"HOME": tmp, "AGENT_HUD_DATA_DIR": dd, "PATH": ""}
	st := bm.InspectBinary("2.0.2", env)
	if strings.TrimSpace(st.PublishLockWarning) == "" {
		t.Fatalf("expected InspectBinary PublishLockWarning for invalid old_moved tx missing oldName/oldSha256, got empty")
	}
}
