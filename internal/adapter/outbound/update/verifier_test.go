package update_test

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sync/atomic"
	"testing"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/update"
	"github.com/FlameMida/agent-hud/internal/port"
)

func writeTarGzFile(t *testing.T, dst string, entries []tarEntry) {
	t.Helper()
	var buf bytes.Buffer
	gw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gw)
	for _, e := range entries {
		hdr := &tar.Header{
			Name:     e.name,
			Typeflag: e.typeflag,
			Linkname: e.linkname,
			Mode:     0o755,
			Size:     int64(len(e.body)),
		}
		if hdr.Typeflag == 0 {
			hdr.Typeflag = tar.TypeReg
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatalf("tar header %s: %v", e.name, err)
		}
		if hdr.Typeflag == tar.TypeReg && len(e.body) > 0 {
			if _, err := tw.Write(e.body); err != nil {
				t.Fatalf("tar write %s: %v", e.name, err)
			}
		}
	}
	_ = tw.Close()
	_ = gw.Close()
	if err := os.WriteFile(dst, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
}

type tarEntry struct {
	name     string
	typeflag byte
	linkname string
	body     []byte
}

func writeZipFile(t *testing.T, dst string, entries map[string][]byte) {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, body := range entries {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatalf("zip create %s: %v", name, err)
		}
		if _, err := w.Write(body); err != nil {
			t.Fatalf("zip write %s: %v", name, err)
		}
	}
	_ = zw.Close()
	if err := os.WriteFile(dst, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestArchiveVerifierAndPostApplyRunner_SecurityGates(t *testing.T) {
	ctx := context.Background()
	binBody := []byte("#!/bin/sh\necho 'agent-hud 2.0.3'\n")
	binSHA := sha256HexBytes(binBody)

	// 1. Valid real-structure .tar.gz and .zip archives (with LICENSE, README.md, agent-hud[.exe]) pass!
	t.Run("valid_targz_and_zip_with_docs_pass", func(t *testing.T) {
		tmp := t.TempDir()
		stageDir := filepath.Join(tmp, "stage")

		var probeCalls atomic.Int32
		v := update.NewArchiveVerifier(update.WithVersionProbeFn(func(_ context.Context, binPath string) (string, error) {
			probeCalls.Add(1)
			return "agent-hud 2.0.3", nil
		}))

		tgz := filepath.Join(tmp, "release.tar.gz")
		writeTarGzFile(t, tgz, []tarEntry{
			{name: "LICENSE", body: []byte("GPL-3.0\n")},
			{name: "README.md", body: []byte("# agent-hud\n")},
			{name: "agent-hud", body: binBody},
		})
		outBin, err := v.ExtractAndVerify(ctx, port.ArchiveVerifyRequest{
			ArchivePath:       tgz,
			GOOS:              "linux",
			ExpectedBinSHA256: binSHA,
			ExpectedVersion:   "2.0.3",
			StageDir:          stageDir,
		})
		if err != nil {
			t.Fatalf("valid tar.gz failed: %v", err)
		}
		if _, sErr := os.Stat(outBin); sErr != nil {
			t.Fatalf("staged binary missing: %v", sErr)
		}
		if probeCalls.Load() != 1 {
			t.Fatalf("expected 1 version probe call, got %d", probeCalls.Load())
		}

		// Valid .zip for windows
		zp := filepath.Join(tmp, "release.zip")
		writeZipFile(t, zp, map[string][]byte{
			"LICENSE":       []byte("GPL-3.0\n"),
			"README.md":     []byte("# agent-hud\n"),
			"agent-hud.exe": binBody,
		})
		outExe, err := v.ExtractAndVerify(ctx, port.ArchiveVerifyRequest{
			ArchivePath:       zp,
			GOOS:              "windows",
			ExpectedBinSHA256: binSHA,
			ExpectedVersion:   "2.0.3",
			StageDir:          stageDir,
		})
		if err != nil {
			t.Fatalf("valid zip failed: %v", err)
		}
		if filepath.Ext(outExe) != ".exe" {
			t.Fatalf("expected .exe staged output for windows, got %s", outExe)
		}
	})

	// 2. Malicious archives: hardlink, symlink, ../ traversal, duplicate target, >128 entries, >64MiB+1, SHA mismatch
	//    ALL fail closed, leave ZERO stage residue, and invoke versionProbeFn STRICTLY 0 times!
	t.Run("malicious_archives_fail_closed_with_zero_probe_calls", func(t *testing.T) {
		var probeCalls atomic.Int32
		v := update.NewArchiveVerifier(update.WithVersionProbeFn(func(_ context.Context, binPath string) (string, error) {
			probeCalls.Add(1)
			return "agent-hud 2.0.3", nil
		}))

		runBad := func(name string, entries []tarEntry, wantSHA string) {
			t.Helper()
			tmp := t.TempDir()
			stageDir := filepath.Join(tmp, "stage")
			arc := filepath.Join(tmp, name+".tar.gz")
			writeTarGzFile(t, arc, entries)
			if _, err := v.ExtractAndVerify(ctx, port.ArchiveVerifyRequest{
				ArchivePath:       arc,
				GOOS:              "linux",
				ExpectedBinSHA256: wantSHA,
				ExpectedVersion:   "2.0.3",
				StageDir:          stageDir,
			}); err == nil {
				t.Fatalf("case %s unexpectedly succeeded", name)
			}
			if ents, err := os.ReadDir(stageDir); err == nil && len(ents) > 0 {
				t.Fatalf("case %s left residue in stageDir: %v", name, ents)
			}
		}

		// Hardlink (TypeLink)
		runBad("hardlink", []tarEntry{
			{name: "evil", typeflag: tar.TypeLink, linkname: "/etc/passwd"},
			{name: "agent-hud", body: binBody},
		}, binSHA)
		// Symlink
		runBad("symlink", []tarEntry{
			{name: "link", typeflag: tar.TypeSymlink, linkname: "/bin/sh"},
			{name: "agent-hud", body: binBody},
		}, binSHA)
		// Path traversal
		runBad("traversal", []tarEntry{
			{name: "../escape", body: []byte("x")},
			{name: "agent-hud", body: binBody},
		}, binSHA)
		// Duplicate target entry
		runBad("duplicate_target", []tarEntry{
			{name: "agent-hud", body: binBody},
			{name: "./agent-hud", body: binBody},
		}, binSHA)
		// >128 entries
		many := make([]tarEntry, 0, 130)
		many = append(many, tarEntry{name: "agent-hud", body: binBody})
		for i := 0; i < 129; i++ {
			many = append(many, tarEntry{name: fmt.Sprintf("f%03d.txt", i), body: []byte("x")})
		}
		runBad("too_many_entries", many, binSHA)
		// Secondary SHA-256 mismatch
		runBad("sha_mismatch", []tarEntry{
			{name: "agent-hud", body: []byte("tampered-binary")},
		}, binSHA)

		// >64 MiB + 1 expanded size bomb (zeros compress tiny in gzip!)
		bigZeros := bytes.Repeat([]byte{0}, (64<<20)+1)
		runBad("oversized_expanded", []tarEntry{
			{name: "agent-hud", body: bigZeros},
		}, sha256HexBytes(bigZeros))

		if probeCalls.Load() != 0 {
			t.Fatalf("malicious archives invoked version probe %d times, want STRICTLY 0", probeCalls.Load())
		}
	})

	// 3. ExecPostApplyRunner refuses symlink target or live SHA-256 mismatch before spawning subprocess!
	t.Run("post_apply_runner_refuses_symlink_and_sha_mismatch", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("POSIX script marker test runs on Unix")
		}
		tmp := t.TempDir()
		marker := filepath.Join(tmp, "SPAWNED")
		script := filepath.Join(tmp, "agent-hud")
		body := []byte("#!/bin/sh\ntouch '" + marker + "'\necho '{\"ok\":true,\"postApplyActions\":[]}'\n")
		if err := os.WriteFile(script, body, 0o755); err != nil {
			t.Fatal(err)
		}
		sym := filepath.Join(tmp, "agent-hud-link")
		if err := os.Symlink(script, sym); err != nil {
			t.Fatal(err)
		}

		runner := update.NewPostApplyRunner()
		// Symlink target refused!
		if _, err := runner.RunPostApply(ctx, port.PostApplyRunRequest{
			BinaryPath:      sym,
			FromVersion:     "2.0.2",
			ExpectedVersion: "2.0.3",
			ExpectedSHA256:  sha256HexBytes(body),
		}); err == nil {
			t.Fatalf("expected symlink target rejected")
		}
		// SHA mismatch refused!
		if _, err := runner.RunPostApply(ctx, port.PostApplyRunRequest{
			BinaryPath:      script,
			FromVersion:     "2.0.2",
			ExpectedVersion: "2.0.3",
			ExpectedSHA256:  sha256HexBytes([]byte("different-bytes")),
		}); err == nil {
			t.Fatalf("expected SHA mismatch rejected")
		}
		if _, err := os.Lstat(marker); !os.IsNotExist(err) {
			t.Fatalf("ExecPostApplyRunner spawned subprocess despite failing pre-exec security gate!")
		}
	})
}

func TestArchiveVerifier_RejectsPrereleaseVersionOutput(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	stageDir := filepath.Join(tmp, "stage")
	binBody := []byte("fake-prerelease-binary-2.0.3-rc.1")
	binSHA := sha256HexBytes(binBody)
	arcPath := filepath.Join(tmp, "release.tar.gz")
	writeTarGzFile(t, arcPath, []tarEntry{
		{name: "agent-hud", body: binBody},
	})

	v := update.NewArchiveVerifier(update.WithVersionProbeFn(func(context.Context, string) (string, error) {
		return "agent-hud 2.0.3-rc.1", nil
	}))
	if _, err := v.ExtractAndVerify(ctx, port.ArchiveVerifyRequest{
		ArchivePath:       arcPath,
		GOOS:              "linux",
		ExpectedBinSHA256: binSHA,
		ExpectedVersion:   "2.0.3",
		StageDir:          stageDir,
	}); err == nil {
		t.Fatalf("expected Gate 4 to reject prerelease output 'agent-hud 2.0.3-rc.1' for expected stable '2.0.3'")
	}
}
