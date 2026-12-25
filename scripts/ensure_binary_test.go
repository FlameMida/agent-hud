package scripts_test

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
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

func buildTarGz(t *testing.T, files map[string][]byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	gw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gw)
	for name, content := range files {
		hdr := &tar.Header{
			Name: name,
			Mode: 0o755,
			Size: int64(len(content)),
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatalf("tar write header %s: %v", name, err)
		}
		if _, err := tw.Write(content); err != nil {
			t.Fatalf("tar write body %s: %v", name, err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatalf("tar close: %v", err)
	}
	if err := gw.Close(); err != nil {
		t.Fatalf("gzip close: %v", err)
	}
	return buf.Bytes()
}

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
			"AGENT_HUD_RETRY_DELAY=0",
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

	archiveBytes := buildTarGz(t, map[string][]byte{
		"agent-hud": binBytes,
		"LICENSE":   []byte("GPL-3.0\n"),
		"README.md": []byte("# agent-hud\n"),
	})
	archiveSum := sha256.Sum256(archiveBytes)
	goodArchiveSHA := hex.EncodeToString(archiveSum[:])

	// 4. Downloads .tar.gz archive, verifies both archive & binary SHA-256, extracts cleanly with zero temp residue.
	t.Run("downloads tar.gz archive and verifies archive and binary sha256", func(t *testing.T) {
		archSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/agent-hud-v1.0.0-darwin-arm64.tar.gz" {
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write(archiveBytes)
				return
			}
			http.NotFound(w, r)
		}))
		defer archSrv.Close()

		dataDir := filepath.Join(t.TempDir(), "agent-hud")
		cmd := exec.Command("sh", scriptPath)
		cmd.Env = append(os.Environ(),
			"AGENT_HUD_DATA_DIR="+dataDir,
			"AGENT_HUD_DOWNLOAD_URL="+archSrv.URL+"/agent-hud-v1.0.0-darwin-arm64.tar.gz?token=test",
			"AGENT_HUD_EXPECTED_ARCHIVE_SHA256="+goodArchiveSHA,
			"AGENT_HUD_EXPECTED_SHA256="+goodSHA,
			"AGENT_HUD_RETRY_DELAY=0",
		)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("archive download failed: %v\n%s", err, string(out))
		}
		targetBin := filepath.Join(dataDir, "bin", "agent-hud")
		verOut, err := exec.Command(targetBin, "--version").CombinedOutput()
		if err != nil {
			t.Fatalf("run archive-installed binary --version failed: %v\n%s", err, string(verOut))
		}
		if !strings.Contains(string(verOut), "agent-hud") {
			t.Errorf("unexpected --version output: %q", string(verOut))
		}
		entries, rErr := os.ReadDir(filepath.Join(dataDir, "bin"))
		if rErr != nil {
			t.Fatalf("readdir bin: %v", rErr)
		}
		var names []string
		for _, ent := range entries {
			names = append(names, ent.Name())
		}
		allowedBinFiles := map[string]bool{
			".agent-hud-managed.json": true,
			"agent-hud":               true,
			"agent-hud-publish.flock": true,
			"lifecycle-binary.flock":  true,
		}
		seenRequired := map[string]bool{}
		for _, n := range names {
			if !allowedBinFiles[n] {
				t.Errorf("unexpected leftover file %q in bin dir (got %v)", n, names)
			}
			seenRequired[n] = true
		}
		if !seenRequired[".agent-hud-managed.json"] || !seenRequired["agent-hud"] {
			t.Errorf("expected .agent-hud-managed.json and agent-hud in bin dir, got %v", names)
		}
		metaBytes, mErr := os.ReadFile(filepath.Join(dataDir, "bin", ".agent-hud-managed.json"))
		if mErr != nil {
			t.Fatalf("read .agent-hud-managed.json: %v", mErr)
		}
		var meta struct {
			SchemaVersion int    `json:"schemaVersion"`
			BinaryName    string `json:"binaryName"`
			SHA256        string `json:"sha256"`
			PublishGenID  string `json:"publishGenId"`
		}
		if uErr := json.Unmarshal(metaBytes, &meta); uErr != nil {
			t.Fatalf("unmarshal .agent-hud-managed.json: %v (%s)", uErr, string(metaBytes))
		}
		if meta.SchemaVersion != 1 || meta.BinaryName != "agent-hud" || meta.SHA256 != goodSHA || len(meta.PublishGenID) != 16 {
			t.Errorf("unexpected .agent-hud-managed.json = %+v, want schemaVersion=1 binaryName=agent-hud sha256=%s 16-hex publishGenId", meta, goodSHA)
		}
	})

	// 5. Rejects tar.gz archive when archive SHA-256 mismatches (fail-closed, zero leftover files).
	t.Run("rejects mismatched archive sha256 fail-closed", func(t *testing.T) {
		archSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(archiveBytes)
		}))
		defer archSrv.Close()

		dataDir := filepath.Join(t.TempDir(), "agent-hud")
		cmd := exec.Command("sh", scriptPath)
		cmd.Env = append(os.Environ(),
			"AGENT_HUD_DATA_DIR="+dataDir,
			"AGENT_HUD_DOWNLOAD_URL="+archSrv.URL+"/agent-hud-v1.0.0-test.tar.gz",
			"AGENT_HUD_EXPECTED_ARCHIVE_SHA256="+badSHA,
			"AGENT_HUD_EXPECTED_SHA256="+goodSHA,
			"AGENT_HUD_RETRY_DELAY=0",
			"AGENT_HUD_DOWNLOAD_RETRIES=0",
		)
		out, err := cmd.CombinedOutput()
		if err == nil {
			t.Fatalf("expected non-zero exit on archive SHA-256 mismatch, got success:\n%s", string(out))
		}
		entries, rErr := os.ReadDir(filepath.Join(dataDir, "bin"))
		if rErr == nil && len(entries) > 0 {
			t.Errorf("expected zero leftover files in bin dir after archive SHA mismatch, got %d", len(entries))
		}
	})

	// 6. Retries transient HTTP failures on the same URL before succeeding.
	t.Run("retries transient failures before succeeding", func(t *testing.T) {
		var hits atomic.Int32
		flakySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			n := hits.Add(1)
			if n < 3 {
				w.WriteHeader(http.StatusServiceUnavailable)
				_, _ = w.Write([]byte("temporary outage"))
				return
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(archiveBytes)
		}))
		defer flakySrv.Close()

		dataDir := filepath.Join(t.TempDir(), "agent-hud")
		cmd := exec.Command("sh", scriptPath)
		cmd.Env = append(os.Environ(),
			"AGENT_HUD_DATA_DIR="+dataDir,
			"AGENT_HUD_DOWNLOAD_URL="+flakySrv.URL+"/agent-hud-v1.0.0-retry.tar.gz",
			"AGENT_HUD_EXPECTED_ARCHIVE_SHA256="+goodArchiveSHA,
			"AGENT_HUD_EXPECTED_SHA256="+goodSHA,
			"AGENT_HUD_DOWNLOAD_RETRIES=2",
			"AGENT_HUD_RETRY_DELAY=0",
		)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("expected retry to succeed on 3rd attempt, got error: %v\n%s", err, string(out))
		}
		if got := hits.Load(); got != 3 {
			t.Errorf("expected 3 HTTP attempts, got %d", got)
		}
	})

	// 7. Fails over across backup mirror URLs (both HTTP error and corrupted/tampered mirror).
	t.Run("fails over from failing and tampered mirrors to healthy backup mirror", func(t *testing.T) {
		var badHits, corruptHits, goodHits atomic.Int32
		mirrorSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/m1/agent-hud.tar.gz":
				badHits.Add(1)
				w.WriteHeader(http.StatusBadGateway)
			case "/m2/agent-hud.tar.gz":
				corruptHits.Add(1)
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte("<html>rate limit page</html>"))
			case "/m3/agent-hud.tar.gz":
				goodHits.Add(1)
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write(archiveBytes)
			default:
				http.NotFound(w, r)
			}
		}))
		defer mirrorSrv.Close()

		urls := strings.Join([]string{
			mirrorSrv.URL + "/m1/agent-hud.tar.gz",
			mirrorSrv.URL + "/m2/agent-hud.tar.gz",
			mirrorSrv.URL + "/m3/agent-hud.tar.gz",
		}, ",")

		dataDir := filepath.Join(t.TempDir(), "agent-hud")
		cmd := exec.Command("sh", scriptPath)
		cmd.Env = append(os.Environ(),
			"AGENT_HUD_DATA_DIR="+dataDir,
			"AGENT_HUD_DOWNLOAD_URLS="+urls,
			"AGENT_HUD_EXPECTED_ARCHIVE_SHA256="+goodArchiveSHA,
			"AGENT_HUD_EXPECTED_SHA256="+goodSHA,
			"AGENT_HUD_DOWNLOAD_RETRIES=1",
			"AGENT_HUD_RETRY_DELAY=0",
		)
		var stdout, stderr bytes.Buffer
		cmd.Stdout = &stdout
		cmd.Stderr = &stderr
		if err := cmd.Run(); err != nil {
			t.Fatalf("expected failover to healthy mirror m3, got error: %v\nstdout=%s\nstderr=%s", err, stdout.String(), stderr.String())
		}
		targetBin := filepath.Join(dataDir, "bin", "agent-hud")
		if strings.TrimSpace(stdout.String()) != targetBin {
			t.Errorf("stdout must contain only target binary path %q, got %q", targetBin, stdout.String())
		}
		if badHits.Load() < 1 || corruptHits.Load() < 1 || goodHits.Load() != 1 {
			t.Errorf("unexpected mirror hit counts: bad=%d corrupt=%d good=%d", badHits.Load(), corruptHits.Load(), goodHits.Load())
		}
	})

	// 8. Mirror template expansion with AGENT_HUD_MIRRORS + AGENT_HUD_MIRROR_FIRST=1.
	t.Run("expands AGENT_HUD_MIRRORS templates and respects AGENT_HUD_MIRROR_FIRST", func(t *testing.T) {
		var gotPath atomic.Value
		mirrorSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotPath.Store(r.URL.Path)
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(archiveBytes)
		}))
		defer mirrorSrv.Close()

		dataDir := filepath.Join(t.TempDir(), "agent-hud")
		cmd := exec.Command("sh", scriptPath)
		cmd.Env = append(os.Environ(),
			"AGENT_HUD_DATA_DIR="+dataDir,
			"AGENT_HUD_VERSION=1.2.3",
			"AGENT_HUD_MIRRORS="+mirrorSrv.URL+"/mirror/{version}/{asset}",
			"AGENT_HUD_MIRROR_FIRST=1",
			"AGENT_HUD_EXPECTED_ARCHIVE_SHA256="+goodArchiveSHA,
			"AGENT_HUD_EXPECTED_SHA256="+goodSHA,
			"AGENT_HUD_DOWNLOAD_RETRIES=0",
			"AGENT_HUD_RETRY_DELAY=0",
		)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("mirror template download failed: %v\n%s", err, string(out))
		}
		p, _ := gotPath.Load().(string)
		if !strings.HasPrefix(p, "/mirror/1.2.3/agent-hud-v1.2.3-") || !strings.HasSuffix(p, ".tar.gz") {
			t.Errorf("unexpected expanded mirror path: %q", p)
		}
	})

	// 8b. Prefix-style mirror expands to <mirror>/https://github.com/.../agent-hud-v<ver>-<os>-<arch>.tar.gz.
	t.Run("expands prefix-style AGENT_HUD_MIRRORS with archive URL", func(t *testing.T) {
		var gotPath atomic.Value
		mirrorSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotPath.Store(r.URL.Path)
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(archiveBytes)
		}))
		defer mirrorSrv.Close()

		dataDir := filepath.Join(t.TempDir(), "agent-hud")
		cmd := exec.Command("sh", scriptPath)
		cmd.Env = append(os.Environ(),
			"AGENT_HUD_DATA_DIR="+dataDir,
			"AGENT_HUD_VERSION=1.2.3",
			"AGENT_HUD_MIRRORS="+mirrorSrv.URL+"/",
			"AGENT_HUD_MIRROR_FIRST=1",
			"AGENT_HUD_EXPECTED_ARCHIVE_SHA256="+goodArchiveSHA,
			"AGENT_HUD_EXPECTED_SHA256="+goodSHA,
			"AGENT_HUD_DOWNLOAD_RETRIES=0",
			"AGENT_HUD_RETRY_DELAY=0",
		)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("prefix mirror download failed: %v\n%s", err, string(out))
		}
		p, _ := gotPath.Load().(string)
		if !strings.Contains(p, "/https://github.com/FlameMida/agent-hud/releases/download/v1.2.3/agent-hud-v1.2.3-") || !strings.HasSuffix(p, ".tar.gz") {
			t.Errorf("unexpected prefix-expanded mirror path: %q", p)
		}
	})

	// 8c. All mirrors tampered -> fails closed without falling back to go build.
	t.Run("all mirrors tampered fails closed without go build fallback", func(t *testing.T) {
		badSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("tampered payload"))
		}))
		defer badSrv.Close()

		dataDir := filepath.Join(t.TempDir(), "agent-hud")
		cmd := exec.Command("sh", scriptPath)
		cmd.Env = append(os.Environ(),
			"AGENT_HUD_DATA_DIR="+dataDir,
			"AGENT_HUD_REPO_ROOT="+root,
			"AGENT_HUD_DOWNLOAD_URLS="+badSrv.URL+"/a.tar.gz,"+badSrv.URL+"/b.tar.gz",
			"AGENT_HUD_EXPECTED_ARCHIVE_SHA256="+goodArchiveSHA,
			"AGENT_HUD_EXPECTED_SHA256="+goodSHA,
			"AGENT_HUD_DOWNLOAD_RETRIES=0",
			"AGENT_HUD_RETRY_DELAY=0",
		)
		out, err := cmd.CombinedOutput()
		if err == nil {
			t.Fatalf("expected fail-closed non-zero exit when all mirrors tampered, got success:\n%s", string(out))
		}
		entries, rErr := os.ReadDir(filepath.Join(dataDir, "bin"))
		if rErr == nil && len(entries) > 0 {
			t.Errorf("expected zero leftover files in bin dir, got %d", len(entries))
		}
	})

	// 8d. Rejects archive containing a symlink named agent-hud.
	t.Run("rejects symlink entry in tar.gz archive", func(t *testing.T) {
		var buf bytes.Buffer
		gw := gzip.NewWriter(&buf)
		tw := tar.NewWriter(gw)
		if err := tw.WriteHeader(&tar.Header{
			Name:     "agent-hud",
			Typeflag: tar.TypeSymlink,
			Linkname: "/bin/sh",
			Mode:     0o777,
		}); err != nil {
			t.Fatalf("write symlink tar header: %v", err)
		}
		_ = tw.Close()
		_ = gw.Close()
		symTar := buf.Bytes()

		symSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(symTar)
		}))
		defer symSrv.Close()

		dataDir := filepath.Join(t.TempDir(), "agent-hud")
		cmd := exec.Command("sh", scriptPath)
		cmd.Env = append(os.Environ(),
			"AGENT_HUD_DATA_DIR="+dataDir,
			"AGENT_HUD_DOWNLOAD_URL="+symSrv.URL+"/sym.tar.gz",
			"AGENT_HUD_EXPECTED_SHA256="+goodSHA,
			"AGENT_HUD_DOWNLOAD_RETRIES=0",
			"AGENT_HUD_RETRY_DELAY=0",
		)
		out, err := cmd.CombinedOutput()
		if err == nil {
			t.Fatalf("expected symlink archive to fail closed, got success:\n%s", string(out))
		}
		entries, rErr := os.ReadDir(filepath.Join(dataDir, "bin"))
		if rErr == nil && len(entries) > 0 {
			t.Errorf("expected zero leftover files in bin dir after symlink rejection, got %d", len(entries))
		}
	})

	// 9. Validate dual plugin manifests with real local claude & agy CLIs when present.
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

func TestInstallScriptsPathOptOutAndLockInternalAntiDowngrade(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX install.sh & ensure-binary.sh test runs on Unix")
	}

	root := repoRoot(t)
	installSh := filepath.Join(root, "scripts", "install.sh")
	ensureSh := filepath.Join(root, "scripts", "ensure-binary.sh")

	// Build a real CLI binary once for install.sh tests (which invoke "$BIN_PATH" path install).
	builtBin := filepath.Join(t.TempDir(), "agent-hud-real")
	buildCmd := exec.Command("go", "build", "-ldflags", "-X github.com/FlameMida/agent-hud/internal/adapter/inbound/cli.Version=2.0.3", "-o", builtBin, "./cmd/agent-hud")
	buildCmd.Dir = root
	if out, err := buildCmd.CombinedOutput(); err != nil {
		t.Fatalf("build agent-hud: %v\n%s", err, string(out))
	}
	realBytes, err := os.ReadFile(builtBin)
	if err != nil {
		t.Fatal(err)
	}
	realSum := sha256.Sum256(realBytes)
	realSHA := hex.EncodeToString(realSum[:])

	npmArch := runtime.GOARCH
	if npmArch == "amd64" {
		npmArch = "x64"
	}
	fakeRepo := filepath.Join(t.TempDir(), "fake-repo")
	npmBinDir := filepath.Join(fakeRepo, "node_modules", "@agent-hud", runtime.GOOS+"-"+npmArch, "bin")
	_ = os.MkdirAll(npmBinDir, 0o755)
	_ = os.WriteFile(filepath.Join(npmBinDir, "agent-hud"), realBytes, 0o755)

	// 1. scripts/install.sh default PATH install, --no-modify-path, and --no-modify-path --wire arbitrary order.
	t.Run("install_sh_default_and_no_modify_path", func(t *testing.T) {
		tmp := t.TempDir()
		home := filepath.Join(tmp, "home")
		dd := filepath.Join(tmp, "data")
		_ = os.MkdirAll(home, 0o700)
		zshrc := filepath.Join(home, ".zshrc")
		_ = os.WriteFile(zshrc, []byte("# user\n"), 0o600)

		cmd := exec.Command("sh", installSh)
		cmd.Env = []string{
			"PATH=" + os.Getenv("PATH"),
			"HOME=" + home,
			"SHELL=/bin/zsh",
			"AGENT_HUD_DATA_DIR=" + dd,
			"AGENT_HUD_VERSION=2.0.3",
			"AGENT_HUD_REPO_ROOT=" + fakeRepo,
			"AGENT_HUD_EXPECTED_SHA256=" + realSHA,
		}
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("install.sh default failed: %v\n%s", err, string(out))
		}
		if _, err := os.Readlink(filepath.Join(home, ".local", "bin", "agent-hud")); err != nil {
			t.Fatalf("install.sh did not create managed symlink: %v", err)
		}
		z, _ := os.ReadFile(zshrc)
		if !strings.Contains(string(z), "# >>> agent-hud >>>") {
			t.Fatalf("install.sh did not add managed PATH block to .zshrc:\n%s", string(z))
		}

		// With --no-modify-path: does NOT touch symlink or .zshrc.
		tmp2 := t.TempDir()
		home2 := filepath.Join(tmp2, "home")
		dd2 := filepath.Join(tmp2, "data")
		_ = os.MkdirAll(home2, 0o700)
		zshrc2 := filepath.Join(home2, ".zshrc")
		_ = os.WriteFile(zshrc2, []byte("# user2\n"), 0o600)
		cmd2 := exec.Command("sh", installSh, "--no-modify-path")
		cmd2.Env = []string{
			"PATH=" + os.Getenv("PATH"),
			"HOME=" + home2,
			"SHELL=/bin/zsh",
			"AGENT_HUD_DATA_DIR=" + dd2,
			"AGENT_HUD_VERSION=2.0.3",
			"AGENT_HUD_REPO_ROOT=" + fakeRepo,
			"AGENT_HUD_EXPECTED_SHA256=" + realSHA,
		}
		if out, err := cmd2.CombinedOutput(); err != nil {
			t.Fatalf("install.sh --no-modify-path failed: %v\n%s", err, string(out))
		}
		if _, err := os.Lstat(filepath.Join(home2, ".local", "bin", "agent-hud")); !os.IsNotExist(err) {
			t.Fatalf("--no-modify-path created symlink")
		}
		if z2, _ := os.ReadFile(zshrc2); string(z2) != "# user2\n" {
			t.Fatalf("--no-modify-path modified .zshrc: %q", string(z2))
		}

		// Arbitrary arg order: --no-modify-path --wire claude
		claudeDir := filepath.Join(tmp2, "claude")
		_ = os.MkdirAll(claudeDir, 0o700)
		cmd3 := exec.Command("sh", installSh, "--no-modify-path", "--wire", "claude")
		cmd3.Env = []string{
			"PATH=" + os.Getenv("PATH"),
			"HOME=" + home2,
			"SHELL=/bin/zsh",
			"CLAUDE_CONFIG_DIR=" + claudeDir,
			"AGENT_HUD_DATA_DIR=" + dd2,
			"AGENT_HUD_VERSION=2.0.3",
			"AGENT_HUD_REPO_ROOT=" + fakeRepo,
			"AGENT_HUD_EXPECTED_SHA256=" + realSHA,
		}
		if out, err := cmd3.CombinedOutput(); err != nil {
			t.Fatalf("install.sh --no-modify-path --wire claude failed: %v\n%s", err, string(out))
		}
		if _, err := os.Stat(filepath.Join(claudeDir, "settings.json")); err != nil {
			t.Fatalf("--wire claude did not create settings.json: %v", err)
		}
	})

	// 2. Drive ALL POSIX rows from scripts/testdata/publish_tx_matrix.json through ensure-binary.sh!
	t.Run("ensure_binary_sh_publish_tx_matrix", func(t *testing.T) {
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
				ExpectTmpAbsent bool              `json:"expectTmpAbsent"`
				ExpectTxAbsent  bool              `json:"expectTxAbsent"`
			} `json:"cases"`
		}
		if err := json.Unmarshal(raw, &doc); err != nil {
			t.Fatal(err)
		}

		payloads := map[string][]byte{
			"OLD":   []byte("#!/bin/sh\necho \"agent-hud 2.0.2\"\n"),
			"NEW":   []byte("#!/bin/sh\necho \"agent-hud 2.0.3\"\n"),
			"SAME":  []byte("#!/bin/sh\necho \"agent-hud 2.0.2\"\n"),
			"OTHER": []byte("#!/bin/sh\necho \"third-party\"\n"),
		}
		shas := map[string]string{}
		for k, v := range payloads {
			s := sha256.Sum256(v)
			shas[k] = hex.EncodeToString(s[:])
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

		// Candidate v1.0.0 binary (strictly lower than 2.0.2/2.0.3 so anti-downgrade preserves recovered target & publishGenId).
		lowBytes := []byte("#!/bin/sh\necho \"agent-hud 1.0.0\"\n")
		lowSum := sha256.Sum256(lowBytes)
		lowSHA := hex.EncodeToString(lowSum[:])
		lowRepo := filepath.Join(t.TempDir(), "low-repo")
		lowNpmDir := filepath.Join(lowRepo, "node_modules", "@agent-hud", runtime.GOOS+"-"+npmArch, "bin")
		_ = os.MkdirAll(lowNpmDir, 0o755)
		_ = os.WriteFile(filepath.Join(lowNpmDir, "agent-hud"), lowBytes, 0o755)

		for _, tc := range doc.Cases {
			if tc.GOOS == "windows" {
				continue
			}
			t.Run(tc.ID, func(t *testing.T) {
				dd := filepath.Join(t.TempDir(), "data")
				binDir := filepath.Join(dd, "bin")
				_ = os.MkdirAll(binDir, 0o700)
				tmpName := tc.Tx["tmpName"]
				nameMap := map[string]string{"target": "agent-hud", "tmp": tmpName}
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
				if tc.Meta != nil {
					mb, _ := json.Marshal(map[string]any{
						"schemaVersion":   1,
						"binaryName":      "agent-hud",
						"sha256":          resolveSHA(tc.Meta["sha"]),
						"installedAtUnix": 1700000000,
						"publishGenId":    resolveGen(tc.Meta["publishGenId"]),
					})
					_ = os.WriteFile(filepath.Join(binDir, ".agent-hud-managed.json"), mb, 0o600)
				}
				if len(tc.InvalidatedGens) > 0 {
					var inv []string
					for _, g := range tc.InvalidatedGens {
						inv = append(inv, resolveGen(g))
					}
					ib, _ := json.Marshal(map[string]any{"schemaVersion": 1, "invalidatedPublishGenIds": inv})
					_ = os.WriteFile(filepath.Join(binDir, ".agent-hud-gen-invalidated.json"), ib, 0o600)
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

				cmd := exec.Command("sh", ensureSh)
				cmd.Env = append(os.Environ(),
					"AGENT_HUD_DATA_DIR="+dd,
					"AGENT_HUD_VERSION=1.0.0",
					"AGENT_HUD_REPO_ROOT="+lowRepo,
					"AGENT_HUD_EXPECTED_SHA256="+lowSHA,
					"AGENT_HUD_MIRRORS=none",
				)
				out, runErr := cmd.CombinedOutput()
				if tc.ExpectErr {
					if runErr == nil {
						t.Fatalf("case %s expected failure, got success:\n%s", tc.ID, string(out))
					}
					if tmpName == "unrelated-keep.dat" {
						if _, sErr := os.Lstat(filepath.Join(binDir, tmpName)); sErr != nil {
							t.Fatalf("ensure-binary.sh deleted unrelated file %s!", tmpName)
						}
					}
					return
				}
				if runErr != nil {
					t.Fatalf("case %s failed: %v\n%s", tc.ID, runErr, string(out))
				}
				if tc.ExpectTxAbsent {
					if _, err := os.Lstat(filepath.Join(binDir, ".agent-hud-publish-tx.json")); !os.IsNotExist(err) {
						t.Fatalf("case %s left tx file behind", tc.ID)
					}
				}
				if tc.ExpectTmpAbsent && tmpName != "" {
					if _, err := os.Lstat(filepath.Join(binDir, tmpName)); !os.IsNotExist(err) {
						t.Fatalf("case %s left tmp %s behind", tc.ID, tmpName)
					}
				}
				if tc.ExpectTarget != "" && tc.ExpectTarget != "ABSENT" {
					gotBin, _ := os.ReadFile(filepath.Join(binDir, "agent-hud"))
					gotSum := sha256.Sum256(gotBin)
					if hex.EncodeToString(gotSum[:]) != resolveSHA(tc.ExpectTarget) {
						t.Fatalf("case %s target SHA mismatch", tc.ID)
					}
					rawM, _ := os.ReadFile(filepath.Join(binDir, ".agent-hud-managed.json"))
					var m paths.ManagedBinaryMetadata
					_ = json.Unmarshal(rawM, &m)
					if m.PublishGenID != resolveGen(tc.ExpectMetaGen) {
						t.Fatalf("case %s publishGenId=%q, want %q", tc.ID, m.PublishGenID, resolveGen(tc.ExpectMetaGen))
					}
				}
			})
		}
	})

	// 3. Unmanaged third-party script (both default and AGENT_HUD_FORCE=1): fail-closed, ZERO --version exec, ZERO tx, ZERO overwrite!
	t.Run("unmanaged_third_party_zero_exec_and_zero_overwrite", func(t *testing.T) {
		for _, force := range []string{"0", "1"} {
			dd := filepath.Join(t.TempDir(), "data")
			binDir := filepath.Join(dd, "bin")
			_ = os.MkdirAll(binDir, 0o700)
			markerFile := filepath.Join(dd, "EXECUTED_MARKER")
			foreignScript := []byte("#!/bin/sh\ntouch '" + markerFile + "'\necho \"agent-hud 2.0.3\"\n")
			_ = os.WriteFile(filepath.Join(binDir, "agent-hud"), foreignScript, 0o755)

			cmd := exec.Command("sh", ensureSh)
			cmd.Env = append(os.Environ(),
				"AGENT_HUD_DATA_DIR="+dd,
				"AGENT_HUD_VERSION=2.0.3",
				"AGENT_HUD_FORCE="+force,
				"AGENT_HUD_REPO_ROOT="+fakeRepo,
				"AGENT_HUD_EXPECTED_SHA256="+realSHA,
			)
			if out, err := cmd.CombinedOutput(); err == nil {
				t.Fatalf("force=%s expected fail-closed for unmanaged binary, got success:\n%s", force, string(out))
			}
			if _, err := os.Lstat(markerFile); !os.IsNotExist(err) {
				t.Fatalf("force=%s executed unmanaged third-party binary!", force)
			}
			if _, err := os.Lstat(filepath.Join(binDir, ".agent-hud-publish-tx.json")); !os.IsNotExist(err) {
				t.Fatalf("force=%s wrote tx file on unmanaged binary", force)
			}
			got, _ := os.ReadFile(filepath.Join(binDir, "agent-hud"))
			if !bytes.Equal(got, foreignScript) {
				t.Fatalf("force=%s overwrote foreign script!", force)
			}
		}
	})

	// 4. Lock-internal anti-downgrade (preserves 9.9.9) + directory/symlink agent-hud.lock LockUnknown + relative AGENT_HUD_DATA_DIR rejection!
	t.Run("anti_downgrade_dir_lock_and_relative_datadir", func(t *testing.T) {
		dd := filepath.Join(t.TempDir(), "data")
		binDir := filepath.Join(dd, "bin")
		_ = os.MkdirAll(binDir, 0o700)
		v999 := []byte("#!/bin/sh\necho \"agent-hud 9.9.9\"\n")
		s999 := sha256.Sum256(v999)
		_ = os.WriteFile(filepath.Join(binDir, "agent-hud"), v999, 0o755)
		mb, _ := json.Marshal(map[string]any{
			"schemaVersion":   1,
			"binaryName":      "agent-hud",
			"sha256":          hex.EncodeToString(s999[:]),
			"installedAtUnix": 1700000000,
			"publishGenId":    "9999999999999999",
		})
		_ = os.WriteFile(filepath.Join(binDir, ".agent-hud-managed.json"), mb, 0o600)

		cmd := exec.Command("sh", ensureSh)
		cmd.Env = append(os.Environ(),
			"AGENT_HUD_DATA_DIR="+dd,
			"AGENT_HUD_VERSION=2.0.3",
			"AGENT_HUD_REPO_ROOT="+fakeRepo,
			"AGENT_HUD_EXPECTED_SHA256="+realSHA,
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("anti-downgrade run failed: %v\n%s", err, string(out))
		}
		got, _ := os.ReadFile(filepath.Join(binDir, "agent-hud"))
		if !bytes.Equal(got, v999) {
			t.Fatalf("ensure-binary.sh downgraded 9.9.9 to 2.0.3!")
		}

		// Directory at bin/agent-hud.lock -> LockUnknown fail-closed, ZERO writes inside dir!
		ddDir := filepath.Join(t.TempDir(), "data-dirlock")
		lockDir := filepath.Join(ddDir, "bin", "agent-hud.lock")
		_ = os.MkdirAll(lockDir, 0o700)
		cmdDir := exec.Command("sh", ensureSh)
		cmdDir.Env = append(os.Environ(),
			"AGENT_HUD_DATA_DIR="+ddDir,
			"AGENT_HUD_VERSION=2.0.3",
			"AGENT_HUD_REPO_ROOT="+fakeRepo,
			"AGENT_HUD_EXPECTED_SHA256="+realSHA,
		)
		if out, err := cmdDir.CombinedOutput(); err == nil {
			t.Fatalf("expected dir agent-hud.lock to fail closed:\n%s", string(out))
		}
		ents, _ := os.ReadDir(lockDir)
		if len(ents) != 0 {
			t.Fatalf("ensure-binary.sh wrote files inside directory agent-hud.lock: %v", ents)
		}

		// Relative AGENT_HUD_DATA_DIR fails closed without falling back to HOME!
		cmdRel := exec.Command("sh", ensureSh)
		cmdRel.Env = append(os.Environ(),
			"AGENT_HUD_DATA_DIR=relative/path",
			"HOME="+t.TempDir(),
			"AGENT_HUD_VERSION=2.0.3",
			"AGENT_HUD_REPO_ROOT="+fakeRepo,
			"AGENT_HUD_EXPECTED_SHA256="+realSHA,
		)
		if out, err := cmdRel.CombinedOutput(); err == nil {
			t.Fatalf("relative AGENT_HUD_DATA_DIR unexpectedly succeeded:\n%s", string(out))
		}
	})

	// 5. Dual-reclaimer concurrency (dead legacy lock + concurrent Go & ensure-binary.sh publishers -> max concurrency 1, G1 invalidated!).
	t.Run("dual_reclaimer_go_and_sh_concurrency", func(t *testing.T) {
		dd := filepath.Join(t.TempDir(), "data-conc")
		binDir := filepath.Join(dd, "bin")
		_ = os.MkdirAll(binDir, 0o700)
		vOld := []byte("#!/bin/sh\necho \"agent-hud 2.0.2\"\n")
		sOld := sha256.Sum256(vOld)
		_ = os.WriteFile(filepath.Join(binDir, "agent-hud"), vOld, 0o755)
		mb, _ := json.Marshal(map[string]any{
			"schemaVersion":   1,
			"binaryName":      "agent-hud",
			"sha256":          hex.EncodeToString(sOld[:]),
			"installedAtUnix": 1700000000,
			"publishGenId":    "1111111111111111",
		})
		_ = os.WriteFile(filepath.Join(binDir, ".agent-hud-managed.json"), mb, 0o600)
		_ = os.WriteFile(filepath.Join(binDir, "agent-hud.lock"), []byte("pid=99999999\n"), 0o600)

		var wg sync.WaitGroup
		var shErr error
		wg.Add(2)
		go func() {
			defer wg.Done()
			if u, err := paths.AcquirePublishLock(binDir, 3*time.Second); err == nil {
				time.Sleep(40 * time.Millisecond)
				u()
			}
		}()
		go func() {
			defer wg.Done()
			cmd := exec.Command("sh", ensureSh)
			cmd.Env = append(os.Environ(),
				"AGENT_HUD_DATA_DIR="+dd,
				"AGENT_HUD_VERSION=2.0.3",
				"AGENT_HUD_REPO_ROOT="+fakeRepo,
				"AGENT_HUD_EXPECTED_SHA256="+realSHA,
			)
			_, shErr = cmd.CombinedOutput()
		}()
		wg.Wait()
		if shErr != nil {
			t.Fatalf("concurrent ensure-binary.sh failed: %v", shErr)
		}
		invRaw, err := os.ReadFile(filepath.Join(binDir, ".agent-hud-gen-invalidated.json"))
		if err != nil || !strings.Contains(string(invRaw), "1111111111111111") {
			t.Fatalf("expected G1 persisted in .agent-hud-gen-invalidated.json, got %q err=%v", string(invRaw), err)
		}
	})
}

func TestEnsureBinarySh_ReviewFixes_PrereleaseAndLockReclaimBounded(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell test")
	}
	root := repoRoot(t)
	ensureSh := filepath.Join(root, "scripts", "ensure-binary.sh")

	// Prepare a fake bundled candidate binary reporting stable 2.0.3.
	fakeRepo := t.TempDir()
	npmDir := filepath.Join(fakeRepo, "node_modules", "@agent-hud", runtime.GOOS+"-"+runtime.GOARCH, "bin")
	if runtime.GOARCH == "amd64" {
		npmDir = filepath.Join(fakeRepo, "node_modules", "@agent-hud", runtime.GOOS+"-x64", "bin")
	}
	if err := os.MkdirAll(npmDir, 0o755); err != nil {
		t.Fatal(err)
	}
	stable203 := []byte("#!/bin/sh\necho \"agent-hud 2.0.3\"\n")
	sum203 := sha256.Sum256(stable203)
	sha203 := hex.EncodeToString(sum203[:])
	if err := os.WriteFile(filepath.Join(npmDir, "agent-hud"), stable203, 0o755); err != nil {
		t.Fatal(err)
	}

	t.Run("prerelease_2_0_3_rc1_upgrades_to_stable_2_0_3", func(t *testing.T) {
		dd := filepath.Join(t.TempDir(), "data")
		binDir := filepath.Join(dd, "bin")
		_ = os.MkdirAll(binDir, 0o700)
		rcBin := []byte("#!/bin/sh\necho \"agent-hud 2.0.3-rc.1\"\n")
		rcSum := sha256.Sum256(rcBin)
		_ = os.WriteFile(filepath.Join(binDir, "agent-hud"), rcBin, 0o755)
		mb, _ := json.Marshal(map[string]any{
			"schemaVersion":   1,
			"binaryName":      "agent-hud",
			"sha256":          hex.EncodeToString(rcSum[:]),
			"installedAtUnix": 1700000000,
			"publishGenId":    "1111111111111111",
		})
		_ = os.WriteFile(filepath.Join(binDir, ".agent-hud-managed.json"), mb, 0o600)

		cmd := exec.Command("sh", ensureSh)
		cmd.Env = append(os.Environ(),
			"AGENT_HUD_DATA_DIR="+dd,
			"AGENT_HUD_VERSION=2.0.3",
			"AGENT_HUD_REPO_ROOT="+fakeRepo,
			"AGENT_HUD_EXPECTED_SHA256="+sha203,
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("upgrade from 2.0.3-rc.1 to 2.0.3 failed: %v\n%s", err, string(out))
		}
		got, _ := os.ReadFile(filepath.Join(binDir, "agent-hud"))
		if !bytes.Equal(got, stable203) {
			t.Fatalf("ensure-binary.sh treated 2.0.3-rc.1 as >= 2.0.3 and skipped upgrade! got=%q", string(got))
		}
	})

	t.Run("churning_dead_lock_reclaim_is_bounded_by_deadline", func(t *testing.T) {
		dd := filepath.Join(t.TempDir(), "data-churn")
		binDir := filepath.Join(dd, "bin")
		_ = os.MkdirAll(binDir, 0o700)
		lockPath := filepath.Join(binDir, "agent-hud.lock")
		_ = os.WriteFile(lockPath, []byte("pid=99999999-modern-1700000000-0\n"), 0o600)

		// Concurrently replace agent-hud.lock with a new dead-PID lock file rapidly so
		// verify_lock_unchanged mismatches repeatedly and would spin forever without a deadline!
		stopChurn := make(chan struct{})
		var wg sync.WaitGroup
		wg.Add(1)
		go func() {
			defer wg.Done()
			seq := 1
			for {
				select {
				case <-stopChurn:
					return
				default:
					tmpL := filepath.Join(binDir, ".churn.tmp")
					_ = os.WriteFile(tmpL, []byte("pid=99999999-modern-1700000000-"+string(rune('a'+(seq%26)))+"\n"), 0o600)
					_ = os.Rename(tmpL, lockPath)
					seq++
					time.Sleep(1 * time.Millisecond)
				}
			}
		}()

		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, "sh", ensureSh)
		cmd.Env = append(os.Environ(),
			"AGENT_HUD_DATA_DIR="+dd,
			"AGENT_HUD_VERSION=2.0.3",
			"AGENT_HUD_REPO_ROOT="+fakeRepo,
			"AGENT_HUD_EXPECTED_SHA256="+sha203,
		)
		out, _ := cmd.CombinedOutput()
		close(stopChurn)
		wg.Wait()
		if ctx.Err() == context.DeadlineExceeded {
			t.Fatalf("ensure-binary.sh hung past deadline under churning dead lock! out=%s", string(out))
		}
	})
}
