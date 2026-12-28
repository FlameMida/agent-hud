package scripts_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/paths"
)

func findPowerShell() string {
	if runtime.GOOS == "windows" {
		if p, err := exec.LookPath("powershell.exe"); err == nil {
			return p
		}
	}
	if p, err := exec.LookPath("pwsh"); err == nil {
		return p
	}
	return ""
}

func TestInstallScriptsPS1StaticAndNativeBehavior(t *testing.T) {
	root := repoRoot(t)
	installPS1 := filepath.Join(root, "scripts", "install.ps1")
	ensurePS1 := filepath.Join(root, "scripts", "ensure-binary.ps1")

	// Static presence & key protocol guards on ALL platforms (including POSIX CI).
	installRaw, err := os.ReadFile(installPS1)
	if err != nil {
		t.Fatalf("read scripts/install.ps1: %v", err)
	}
	ensureRaw, err := os.ReadFile(ensurePS1)
	if err != nil {
		t.Fatalf("read scripts/ensure-binary.ps1: %v", err)
	}
	for _, needle := range []string{"NoModifyPath", "Wire", "ensure-binary.ps1", "path", "install"} {
		if !strings.Contains(string(installRaw), needle) {
			t.Errorf("scripts/install.ps1 missing required token %q", needle)
		}
	}
	for _, needle := range []string{
		"LockFileEx",
		"CreateHardLinkW",
		"GetFileInformationByHandle",
		"agent-hud-publish.flock",
		".agent-hud-publish-tx.json",
		".agent-hud-gen-invalidated.json",
		"rollback_pending",
		"publishGenId",
	} {
		if !strings.Contains(string(ensureRaw), needle) {
			t.Errorf("scripts/ensure-binary.ps1 missing required protocol token %q", needle)
		}
	}

	psExe := findPowerShell()
	// On POSIX, if pwsh is available, validate AST parse cleanly; otherwise static checks suffice.
	if runtime.GOOS != "windows" {
		if psExe != "" {
			for _, script := range []string{installPS1, ensurePS1} {
				cmd := exec.Command(psExe, "-NoProfile", "-Command",
					`$errs = $null; [System.Management.Automation.Language.Parser]::ParseFile($env:AGENT_HUD_PARSE_SCRIPT, [ref]$null, [ref]$errs) | Out-Null; if ($errs.Count -gt 0) { $errs | ForEach-Object { [Console]::Error.WriteLine($_.Message) }; exit 1 }`)
				cmd.Env = append(os.Environ(), "AGENT_HUD_PARSE_SCRIPT="+script)
				if out, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("PowerShell AST syntax error in %s: %v\n%s", script, err, string(out))
				}
			}
		}
		return
	}

	if psExe == "" {
		t.Fatalf("powershell.exe / pwsh not found on Windows")
	}

	// Build a real native agent-hud.exe once for Windows runtime tests.
	builtExe := filepath.Join(t.TempDir(), "agent-hud.exe")
	buildCmd := exec.Command("go", "build", "-ldflags", "-X github.com/FlameMida/agent-hud/internal/adapter/inbound/cli.Version=2.0.3", "-o", builtExe, "./cmd/agent-hud")
	buildCmd.Dir = root
	if out, err := buildCmd.CombinedOutput(); err != nil {
		t.Fatalf("build native agent-hud.exe: %v\n%s", err, string(out))
	}
	exeBytes, err := os.ReadFile(builtExe)
	if err != nil {
		t.Fatal(err)
	}
	exeSum := sha256.Sum256(exeBytes)
	exeSHA := hex.EncodeToString(exeSum[:])

	builtOldExe := filepath.Join(t.TempDir(), "agent-hud-old.exe")
	buildOld := exec.Command("go", "build", "-ldflags", "-X github.com/FlameMida/agent-hud/internal/adapter/inbound/cli.Version=2.0.2", "-o", builtOldExe, "./cmd/agent-hud")
	buildOld.Dir = root
	if out, err := buildOld.CombinedOutput(); err != nil {
		t.Fatalf("build old native agent-hud.exe: %v\n%s", err, string(out))
	}
	oldExeBytes, err := os.ReadFile(builtOldExe)
	if err != nil {
		t.Fatal(err)
	}
	oldSum := sha256.Sum256(oldExeBytes)
	oldSHA := hex.EncodeToString(oldSum[:])

	fakeRepo := filepath.Join(t.TempDir(), "fake-repo")
	npmArch := "x64"
	if runtime.GOARCH == "arm64" {
		npmArch = "arm64"
	}
	npmBinDir := filepath.Join(fakeRepo, "node_modules", "@agent-hud", "win32-"+npmArch, "bin")
	_ = os.MkdirAll(npmBinDir, 0o755)
	_ = os.WriteFile(filepath.Join(npmBinDir, "agent-hud.exe"), exeBytes, 0o755)

	// 1. Drive all Windows rows from scripts/testdata/publish_tx_matrix.json through ensure-binary.ps1.
	t.Run("windows_publish_tx_matrix", func(t *testing.T) {
		raw, err := os.ReadFile(filepath.Join(root, "scripts", "testdata", "publish_tx_matrix.json"))
		if err != nil {
			t.Fatal(err)
		}
		var doc struct {
			Cases []struct {
				ID              string            `json:"id"`
				GOOS            string            `json:"goos"`
				RawTx           string            `json:"rawTx"`
				Tx              map[string]string `json:"tx"`
				Files           map[string]string `json:"files"`
				Meta            map[string]string `json:"meta"`
				InvalidatedGens []string          `json:"invalidatedGens"`
				ExpectErr       bool              `json:"expectErr"`
				ExpectTarget    string            `json:"expectTarget"`
				ExpectMetaGen   string            `json:"expectMetaPublishGenId"`
			} `json:"cases"`
		}
		if err := json.Unmarshal(raw, &doc); err != nil {
			t.Fatal(err)
		}
		payloads := map[string][]byte{
			"OLD":   oldExeBytes,
			"NEW":   exeBytes,
			"SAME":  oldExeBytes,
			"OTHER": []byte("foreign-exe-payload"),
		}
		shas := map[string]string{
			"OLD":   oldSHA,
			"NEW":   exeSHA,
			"SAME":  oldSHA,
			"OTHER": func() string { s := sha256.Sum256(payloads["OTHER"]); return hex.EncodeToString(s[:]) }(),
		}
		gens := map[string]string{"G1": "1111111111111111", "G2": "2222222222222222"}
		resolveGen := func(s string) string {
			if v, ok := gens[s]; ok {
				return v
			}
			return s
		}
		resolveSHA := func(s string) string {
			if v, ok := shas[s]; ok {
				return v
			}
			return s
		}

		for _, tc := range doc.Cases {
			if tc.GOOS != "windows" {
				continue
			}
			t.Run(tc.ID, func(t *testing.T) {
				dd := filepath.Join(t.TempDir(), "data")
				binDir := filepath.Join(dd, "bin")
				_ = os.MkdirAll(binDir, 0o700)
				oldName := tc.Tx["oldName"]
				tmpName := tc.Tx["tmpName"]
				nameMap := map[string]string{"target": "agent-hud.exe", "old": oldName, "tmp": tmpName}
				for k, v := range tc.Files {
					if v == "ABSENT" {
						continue
					}
					fn := nameMap[k]
					if fn == "" {
						fn = k
					}
					_ = os.WriteFile(filepath.Join(binDir, fn), payloads[v], 0o755)
				}
				if len(tc.InvalidatedGens) > 0 {
					ids := make([]string, 0, len(tc.InvalidatedGens))
					for _, g := range tc.InvalidatedGens {
						ids = append(ids, resolveGen(g))
					}
					ib, _ := json.Marshal(map[string]any{
						"schemaVersion":            1,
						"invalidatedPublishGenIds": ids,
					})
					_ = os.WriteFile(filepath.Join(binDir, ".agent-hud-gen-invalidated.json"), ib, 0o600)
				}
				if tc.Meta != nil {
					mb, _ := json.Marshal(map[string]any{
						"schemaVersion":   1,
						"binaryName":      "agent-hud.exe",
						"sha256":          resolveSHA(tc.Meta["sha"]),
						"installedAtUnix": 1700000000,
						"publishGenId":    resolveGen(tc.Meta["publishGenId"]),
					})
					_ = os.WriteFile(filepath.Join(binDir, ".agent-hud-managed.json"), mb, 0o600)
				}
				if tc.RawTx != "" {
					_ = os.WriteFile(filepath.Join(binDir, ".agent-hud-publish-tx.json"), []byte(tc.RawTx), 0o600)
				} else if tc.Tx != nil {
					tb, _ := json.Marshal(map[string]any{
						"schemaVersion":   1,
						"txId":            tc.Tx["txId"],
						"pid":             99999999,
						"state":           tc.Tx["state"],
						"targetName":      tc.Tx["targetName"],
						"oldName":         tc.Tx["oldName"],
						"tmpName":         tc.Tx["tmpName"],
						"oldSha256":       resolveSHA(tc.Tx["oldSha"]),
						"newSha256":       resolveSHA(tc.Tx["newSha"]),
						"oldPublishGenId": resolveGen(tc.Tx["oldPublishGenId"]),
						"newPublishGenId": resolveGen(tc.Tx["newPublishGenId"]),
						"newVersion":      tc.Tx["newVersion"],
						"createdAtUnix":   1700000000,
					})
					_ = os.WriteFile(filepath.Join(binDir, ".agent-hud-publish-tx.json"), tb, 0o600)
				}

				// Pass lower AGENT_HUD_VERSION=1.0.0 so after recovery anti-downgrade preserves exact recovered state!
				cmd := exec.Command(psExe, "-NoProfile", "-ExecutionPolicy", "Bypass", "-File", ensurePS1)
				cmd.Env = append(os.Environ(),
					"AGENT_HUD_DATA_DIR="+dd,
					"AGENT_HUD_VERSION=1.0.0",
					"AGENT_HUD_REPO_ROOT="+fakeRepo,
					"AGENT_HUD_EXPECTED_SHA256="+exeSHA,
					"AGENT_HUD_MIRRORS=none",
				)
				out, runErr := cmd.CombinedOutput()
				if tc.ExpectErr {
					if runErr == nil {
						t.Fatalf("expected failure for %s, got success:\n%s", tc.ID, string(out))
					}
					return
				}
				if runErr != nil {
					t.Fatalf("ensure-binary.ps1 failed for %s: %v\n%s", tc.ID, runErr, string(out))
				}
				if tc.ExpectMetaGen != "" && tc.ExpectMetaGen != "ABSENT" {
					rawM, err := os.ReadFile(filepath.Join(binDir, ".agent-hud-managed.json"))
					if err != nil {
						t.Fatal(err)
					}
					var m paths.ManagedBinaryMetadata
					_ = json.Unmarshal(rawM, &m)
					if m.PublishGenID != resolveGen(tc.ExpectMetaGen) {
						t.Fatalf("case %s recovered publishGenId=%q, want %q", tc.ID, m.PublishGenID, resolveGen(tc.ExpectMetaGen))
					}
				}
			})
		}
	})

	// 2. Unmanaged third-party file (default and AGENT_HUD_FORCE=1) fail closed without executing or overwriting.
	t.Run("windows_unmanaged_third_party_fail_closed", func(t *testing.T) {
		for _, force := range []string{"0", "1"} {
			dd := filepath.Join(t.TempDir(), "data")
			binDir := filepath.Join(dd, "bin")
			_ = os.MkdirAll(binDir, 0o700)
			foreign := []byte("foreign-not-managed-binary")
			_ = os.WriteFile(filepath.Join(binDir, "agent-hud.exe"), foreign, 0o755)
			cmd := exec.Command(psExe, "-NoProfile", "-ExecutionPolicy", "Bypass", "-File", ensurePS1)
			cmd.Env = append(os.Environ(),
				"AGENT_HUD_DATA_DIR="+dd,
				"AGENT_HUD_VERSION=2.0.3",
				"AGENT_HUD_FORCE="+force,
				"AGENT_HUD_REPO_ROOT="+fakeRepo,
				"AGENT_HUD_EXPECTED_SHA256="+exeSHA,
			)
			if out, err := cmd.CombinedOutput(); err == nil {
				t.Fatalf("force=%s expected unmanaged fail-closed, got success:\n%s", force, string(out))
			}
			got, _ := os.ReadFile(filepath.Join(binDir, "agent-hud.exe"))
			if !bytes.Equal(got, foreign) {
				t.Fatalf("force=%s overwrote foreign binary", force)
			}
		}
	})

	// 3. Windows kernel lock interop: Go SH + PS1 SH coexist, Go EX blocks PS1 SH, Go SH blocks PS1 EX, Go EX blocks PS1 EX.
	t.Run("windows_kernel_lock_interop", func(t *testing.T) {
		dd := filepath.Join(t.TempDir(), "data")
		binDir := filepath.Join(dd, "bin")
		_ = os.MkdirAll(binDir, 0o700)

		// Go L1a SH + PS1 L1a SH coexist!
		uSH, acq, err := paths.TryAcquireSharedLock(filepath.Join(dd, "lifecycle-data.flock"))
		if err != nil || !acq {
			t.Fatalf("Go L1a SH failed: %v", err)
		}
		cmdOK := exec.Command(psExe, "-NoProfile", "-ExecutionPolicy", "Bypass", "-File", ensurePS1)
		cmdOK.Env = append(os.Environ(),
			"AGENT_HUD_DATA_DIR="+dd,
			"AGENT_HUD_VERSION=2.0.3",
			"AGENT_HUD_REPO_ROOT="+fakeRepo,
			"AGENT_HUD_EXPECTED_SHA256="+exeSHA,
		)
		if out, err := cmdOK.CombinedOutput(); err != nil {
			uSH()
			t.Fatalf("Go SH + PS1 SH should coexist, got err=%v\n%s", err, string(out))
		}
		uSH()

		// Go L1a EX blocks PS1 L1a SH!
		uEX, acqEX, err := paths.TryAcquireFileLock(filepath.Join(dd, "lifecycle-data.flock"))
		if err != nil || !acqEX {
			t.Fatalf("Go L1a EX failed: %v", err)
		}
		cmdBlocked := exec.Command(psExe, "-NoProfile", "-ExecutionPolicy", "Bypass", "-File", ensurePS1)
		cmdBlocked.Env = append(os.Environ(),
			"AGENT_HUD_DATA_DIR="+dd,
			"AGENT_HUD_VERSION=2.0.3",
			"AGENT_HUD_FORCE=1",
			"AGENT_HUD_REPO_ROOT="+fakeRepo,
			"AGENT_HUD_EXPECTED_SHA256="+exeSHA,
		)
		if out, err := cmdBlocked.CombinedOutput(); err == nil {
			uEX()
			t.Fatalf("Go L1a EX must block PS1 L1a SH:\n%s", string(out))
		}
		uEX()

		// Go publish.flock EX blocks PS1 publish.flock EX!
		uPub, acqPub, err := paths.TryAcquireFileLock(filepath.Join(binDir, "agent-hud-publish.flock"))
		if err != nil || !acqPub {
			t.Fatalf("Go publish.flock EX failed: %v", err)
		}
		cmdPubBlocked := exec.Command(psExe, "-NoProfile", "-ExecutionPolicy", "Bypass", "-File", ensurePS1)
		cmdPubBlocked.Env = append(os.Environ(),
			"AGENT_HUD_DATA_DIR="+dd,
			"AGENT_HUD_VERSION=2.0.3",
			"AGENT_HUD_FORCE=1",
			"AGENT_HUD_REPO_ROOT="+fakeRepo,
			"AGENT_HUD_EXPECTED_SHA256="+exeSHA,
		)
		if out, err := cmdPubBlocked.CombinedOutput(); err == nil {
			uPub()
			t.Fatalf("Go publish.flock EX must block PS1 publish.flock EX:\n%s", string(out))
		}
		uPub()

		// Go publish.flock SH blocks PS1 publish.flock EX!
		uPubSH, acqPubSH, err := paths.TryAcquireSharedLock(filepath.Join(binDir, "agent-hud-publish.flock"))
		if err != nil || !acqPubSH {
			t.Fatalf("Go publish.flock SH failed: %v", err)
		}
		cmdPubSHBlocked := exec.Command(psExe, "-NoProfile", "-ExecutionPolicy", "Bypass", "-File", ensurePS1)
		cmdPubSHBlocked.Env = append(os.Environ(),
			"AGENT_HUD_DATA_DIR="+dd,
			"AGENT_HUD_VERSION=2.0.3",
			"AGENT_HUD_FORCE=1",
			"AGENT_HUD_REPO_ROOT="+fakeRepo,
			"AGENT_HUD_EXPECTED_SHA256="+exeSHA,
		)
		if out, err := cmdPubSHBlocked.CombinedOutput(); err == nil {
			uPubSH()
			t.Fatalf("Go publish.flock SH must block PS1 publish.flock EX:\n%s", string(out))
		}
		uPubSH()

		// Concurrent PS1 EX + PS1 EX serialize cleanly with zero failures and zero residual lock/tx!
		var wg sync.WaitGroup
		var okCount atomic.Int32
		for i := 0; i < 3; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				c := exec.Command(psExe, "-NoProfile", "-ExecutionPolicy", "Bypass", "-File", ensurePS1)
				c.Env = append(os.Environ(),
					"AGENT_HUD_DATA_DIR="+dd,
					"AGENT_HUD_VERSION=2.0.3",
					"AGENT_HUD_FORCE=1",
					"AGENT_HUD_REPO_ROOT="+fakeRepo,
					"AGENT_HUD_EXPECTED_SHA256="+exeSHA,
				)
				if _, e := c.CombinedOutput(); e == nil {
					okCount.Add(1)
				}
			}()
		}
		wg.Wait()
		if okCount.Load() != 3 {
			t.Fatalf("expected all 3 concurrent PS1 runs to succeed cleanly, got %d/3", okCount.Load())
		}
		if _, err := os.Lstat(filepath.Join(binDir, "agent-hud.lock")); !os.IsNotExist(err) {
			t.Fatalf("residual bin/agent-hud.lock left after concurrent PS1 runs")
		}
		if _, err := os.Lstat(filepath.Join(binDir, ".agent-hud-publish-tx.json")); !os.IsNotExist(err) {
			t.Fatalf("residual .agent-hud-publish-tx.json left after concurrent PS1 runs")
		}
		_ = time.Now()
	})

	// 4. Truncated dead PID lock token & directory at bin\agent-hud.lock -> LockUnknown fail-closed with zero out-of-bounds writes!
	t.Run("windows_lock_unknown_truncated_and_directory_fail_closed", func(t *testing.T) {
		ddTrunc := filepath.Join(t.TempDir(), "data-trunc")
		binTrunc := filepath.Join(ddTrunc, "bin")
		_ = os.MkdirAll(binTrunc, 0o700)
		truncLock := filepath.Join(binTrunc, "agent-hud.lock")
		_ = os.WriteFile(truncLock, []byte("pid=99999999-modern-\n"), 0o600)
		cTrunc := exec.Command(psExe, "-NoProfile", "-ExecutionPolicy", "Bypass", "-File", ensurePS1)
		cTrunc.Env = append(os.Environ(),
			"AGENT_HUD_DATA_DIR="+ddTrunc,
			"AGENT_HUD_VERSION=2.0.3",
			"AGENT_HUD_REPO_ROOT="+fakeRepo,
			"AGENT_HUD_EXPECTED_SHA256="+exeSHA,
		)
		if out, err := cTrunc.CombinedOutput(); err == nil {
			t.Fatalf("expected truncated dead PID token to fail closed as LockUnknown:\n%s", string(out))
		}
		if _, err := os.Lstat(truncLock); err != nil {
			t.Fatalf("truncated LockUnknown lock file must be preserved untouched")
		}

		ddDir := filepath.Join(t.TempDir(), "data-dirlock")
		lockDir := filepath.Join(ddDir, "bin", "agent-hud.lock")
		_ = os.MkdirAll(lockDir, 0o700)
		cDir := exec.Command(psExe, "-NoProfile", "-ExecutionPolicy", "Bypass", "-File", ensurePS1)
		cDir.Env = append(os.Environ(),
			"AGENT_HUD_DATA_DIR="+ddDir,
			"AGENT_HUD_VERSION=2.0.3",
			"AGENT_HUD_REPO_ROOT="+fakeRepo,
			"AGENT_HUD_EXPECTED_SHA256="+exeSHA,
		)
		if out, err := cDir.CombinedOutput(); err == nil {
			t.Fatalf("expected directory at agent-hud.lock to fail closed:\n%s", string(out))
		}
		ents, _ := os.ReadDir(lockDir)
		if len(ents) != 0 {
			t.Fatalf("ensure-binary.ps1 wrote entries inside directory agent-hud.lock: %v", ents)
		}
	})

	// 5. scripts/install.ps1 native execution with -NoModifyPath (never touches real HKCU registry).
	t.Run("windows_install_ps1_no_modify_path", func(t *testing.T) {
		installPS1 := filepath.Join(root, "scripts", "install.ps1")
		dd := filepath.Join(t.TempDir(), "data-inst")
		cInst := exec.Command(psExe, "-NoProfile", "-ExecutionPolicy", "Bypass", "-File", installPS1, "-NoModifyPath")
		cInst.Env = append(os.Environ(),
			"AGENT_HUD_DATA_DIR="+dd,
			"AGENT_HUD_VERSION=2.0.3",
			"AGENT_HUD_REPO_ROOT="+fakeRepo,
			"AGENT_HUD_EXPECTED_SHA256="+exeSHA,
			"AGENT_HUD_NO_MODIFY_PATH=1",
		)
		if out, err := cInst.CombinedOutput(); err != nil {
			t.Fatalf("install.ps1 -NoModifyPath failed: %v\n%s", err, string(out))
		}
		if _, err := os.Stat(filepath.Join(dd, "bin", "agent-hud.exe")); err != nil {
			t.Fatalf("install.ps1 did not install agent-hud.exe: %v", err)
		}
	})
}
