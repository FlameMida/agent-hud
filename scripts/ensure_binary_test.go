package scripts_test

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func repoRoot(t *testing.T) string {
	t.Helper()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	return filepath.Dir(wd)
}

func TestEnsureBinarySHA256VerificationAndSourceBuildFallback(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("ensure-binary.sh POSIX test runs on Unix")
	}

	root := repoRoot(t)
	scriptPath := filepath.Join(root, "scripts", "ensure-binary.sh")

	// Build a real tiny agent-hud binary once to serve via httptest.Server.
	builtBin := filepath.Join(t.TempDir(), "agent-hud-built")
	buildCmd := exec.Command("go", "build", "-o", builtBin, "./cmd/agent-hud")
	buildCmd.Dir = root
	if out, err := buildCmd.CombinedOutput(); err != nil {
		t.Fatalf("pre-build agent-hud: %v\n%s", err, string(out))
	}
	binBytes, err := os.ReadFile(builtBin)
	if err != nil {
		t.Fatalf("read built binary: %v", err)
	}
	sum := sha256.Sum256(binBytes)
	goodSHA := hex.EncodeToString(sum[:])
	badSHA := strings.Repeat("0", 64)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/binary" {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(binBytes)
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	// 1. Mismatched SHA-256 must fail non-zero and leave ZERO leftover files in stable bin dir.
	t.Run("rejects mismatched sha256 with zero leftover files", func(t *testing.T) {
		dataDir := filepath.Join(t.TempDir(), "agent-hud")
		cmd := exec.Command("sh", scriptPath)
		cmd.Env = append(os.Environ(),
			"AGENT_HUD_DATA_DIR="+dataDir,
			"AGENT_HUD_DOWNLOAD_URL="+srv.URL+"/binary",
			"AGENT_HUD_EXPECTED_SHA256="+badSHA,
		)
		out, err := cmd.CombinedOutput()
		if err == nil {
			t.Fatalf("expected non-zero exit on SHA-256 mismatch, got success:\n%s", string(out))
		}
		low := strings.ToLower(string(out))
		if !strings.Contains(low, "sha-256") && !strings.Contains(low, "sha256") && !strings.Contains(low, "checksum") {
			t.Errorf("expected SHA-256 mismatch error message, got:\n%s", string(out))
		}
		binDir := filepath.Join(dataDir, "bin")
		entries, rErr := os.ReadDir(binDir)
		if rErr == nil && len(entries) > 0 {
			t.Errorf("expected zero leftover files in %s after SHA-256 failure, got %d entries", binDir, len(entries))
		}
	})

	// 1b. Remote download with NO expected SHA-256 and no built-in checksum must fail closed!
	t.Run("fails closed when remote download has no expected sha256", func(t *testing.T) {
		dataDir := filepath.Join(t.TempDir(), "agent-hud")
		cmd := exec.Command("sh", scriptPath)
		cmd.Env = append(os.Environ(),
			"AGENT_HUD_DATA_DIR="+dataDir,
			"AGENT_HUD_DOWNLOAD_URL="+srv.URL+"/binary",
			"AGENT_HUD_VERSION=9.9.9-unverified",
		)
		out, err := cmd.CombinedOutput()
		if err == nil {
			t.Fatalf("expected fail-closed non-zero exit when SHA-256 is absent, got success:\n%s", string(out))
		}
		binDir := filepath.Join(dataDir, "bin")
		entries, rErr := os.ReadDir(binDir)
		if rErr == nil && len(entries) > 0 {
			t.Errorf("expected zero leftover files in %s after fail-closed abort, got %d entries", binDir, len(entries))
		}
	})

	// 2. Matching SHA-256 succeeds and produces executable --version binary.
	t.Run("accepts matching sha256 and runs --version", func(t *testing.T) {
		dataDir := filepath.Join(t.TempDir(), "agent-hud")
		cmd := exec.Command("sh", scriptPath)
		cmd.Env = append(os.Environ(),
			"AGENT_HUD_DATA_DIR="+dataDir,
			"AGENT_HUD_DOWNLOAD_URL="+srv.URL+"/binary",
			"AGENT_HUD_EXPECTED_SHA256="+goodSHA,
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("ensure-binary.sh with valid SHA-256 failed: %v\n%s", err, string(out))
		}
		targetBin := filepath.Join(dataDir, "bin", "agent-hud")
		verOut, err := exec.Command(targetBin, "--version").CombinedOutput()
		if err != nil {
			t.Fatalf("run installed binary --version failed: %v\n%s", err, string(verOut))
		}
		if !strings.Contains(string(verOut), "agent-hud") {
			t.Errorf("unexpected --version output: %q", string(verOut))
		}
	})

	// 3. Offline unreachable URL with go in PATH falls back to `go build ./cmd/agent-hud`.
	t.Run("offline unreachable URL falls back to go build", func(t *testing.T) {
		dataDir := filepath.Join(t.TempDir(), "agent-hud")
		cmd := exec.Command("sh", scriptPath)
		cmd.Env = append(os.Environ(),
			"AGENT_HUD_DATA_DIR="+dataDir,
			"AGENT_HUD_DOWNLOAD_URL=http://127.0.0.1:1/unreachable",
			"AGENT_HUD_REPO_ROOT="+root,
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("offline go build fallback failed: %v\n%s", err, string(out))
		}
		targetBin := filepath.Join(dataDir, "bin", "agent-hud")
		verOut, err := exec.Command(targetBin, "--version").CombinedOutput()
		if err != nil {
			t.Fatalf("run source-built binary --version failed: %v\n%s", err, string(verOut))
		}
		if !strings.Contains(string(verOut), "agent-hud") {
			t.Errorf("unexpected source-built --version output: %q", string(verOut))
		}
	})

	// 4. Validate dual plugin manifests with real local claude & agy CLIs when present.
	t.Run("claude and agy plugin validate pass on repo root", func(t *testing.T) {
		if claudeBin, err := exec.LookPath("claude"); err == nil {
			cmd := exec.Command(claudeBin, "plugin", "validate", root)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Errorf("claude plugin validate failed: %v\n%s", err, string(out))
			}
			// Also validate marketplace.json explicitly.
			mkt := filepath.Join(root, ".claude-plugin", "marketplace.json")
			cmdMkt := exec.Command(claudeBin, "plugin", "validate", mkt)
			if out, err := cmdMkt.CombinedOutput(); err != nil {
				t.Errorf("claude plugin validate marketplace.json failed: %v\n%s", err, string(out))
			}
		}
		if agyBin, err := exec.LookPath("agy"); err == nil {
			cmd := exec.Command(agyBin, "plugin", "validate", root)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Errorf("agy plugin validate failed: %v\n%s", err, string(out))
			}
		}
	})
}
