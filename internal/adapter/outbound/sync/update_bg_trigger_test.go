package sync_test

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	syncadapter "github.com/FlameMida/agent-hud/internal/adapter/outbound/sync"
	"github.com/FlameMida/agent-hud/internal/port"
)

func writeCaptureScript(t *testing.T, path string) {
	t.Helper()
	script := `#!/bin/sh
for a in "$@"; do
  printf '%s\n' "$a"
done > "$CAPTURE_OUT.tmp"
mv "$CAPTURE_OUT.tmp" "$CAPTURE_OUT"
`
	if err := os.WriteFile(path, []byte(script), 0o700); err != nil {
		t.Fatalf("write capture script: %v", err)
	}
}

func assertNoFileCreated(t *testing.T, path string, wait time.Duration) {
	t.Helper()
	time.Sleep(wait)
	if _, err := os.Stat(path); err == nil {
		t.Fatalf("unexpected execution: sentinel/output file %s was created", path)
	}
}

func TestTrustedTriggers_RejectDriftSymlinkBareNameAndPassHostCWD(t *testing.T) {
	t.Run("empty_relative_and_bare_name_rejected_by_both_triggers", func(t *testing.T) {
		for _, bad := range []string{"", "   ", "agent-hud", "./agent-hud", "../agent-hud"} {
			st := syncadapter.NewBackgroundTrigger(bad, nil)
			ut := syncadapter.NewBackgroundUpdateTrigger(bad, nil)

			sErr := st.Trigger(port.BackgroundSyncRequest{Target: "pricing", HostID: "claude"})
			uErr := ut.TriggerUpdate(port.BackgroundUpdateRequest{HostID: "claude"})

			if strings.TrimSpace(bad) == "" {
				if sErr != nil {
					t.Errorf("empty BackgroundTrigger.Trigger err = %v, want nil (quietly disabled)", sErr)
				}
				if uErr != nil {
					t.Errorf("empty BackgroundUpdateTrigger.TriggerUpdate err = %v, want nil (quietly disabled)", uErr)
				}
			} else {
				if sErr == nil {
					t.Errorf("BackgroundTrigger(%q) should reject relative/bare executable", bad)
				}
				if uErr == nil {
					t.Errorf("BackgroundUpdateTrigger(%q) should reject relative/bare executable", bad)
				}
			}
		}
	})

	t.Run("resolve_current_trusted_executable_disables_test_binaries", func(t *testing.T) {
		if got := syncadapter.ResolveCurrentTrustedExecutable("", func() (string, error) {
			return "/tmp/go-build123/b001/cli.test", nil
		}); got != "" {
			t.Fatalf("ResolveCurrentTrustedExecutable(.test) = %q, want empty", got)
		}
		if got := syncadapter.ResolveCurrentTrustedExecutable("", func() (string, error) {
			return `C:\Temp\cli.test.exe`, nil
		}); got != "" {
			t.Fatalf("ResolveCurrentTrustedExecutable(.test.exe) = %q, want empty", got)
		}
		if got := syncadapter.ResolveCurrentTrustedExecutable("", func() (string, error) {
			return "", errors.New("boom")
		}); got != "" {
			t.Fatalf("ResolveCurrentTrustedExecutable(err) = %q, want empty", got)
		}
		tmp := t.TempDir()
		realBin := filepath.Join(tmp, "agent-hud")
		if err := os.WriteFile(realBin, []byte("bin"), 0o700); err != nil {
			t.Fatal(err)
		}
		if got := syncadapter.ResolveCurrentTrustedExecutable(realBin, func() (string, error) {
			return "/tmp/cli.test", nil
		}); got != realBin {
			t.Fatalf("explicit override = %q, want %q", got, realBin)
		}
		if runtime.GOOS != "windows" {
			linkPath := filepath.Join(tmp, "link-agent-hud")
			if err := os.Symlink(realBin, linkPath); err != nil {
				t.Fatal(err)
			}
			resolvedReal, err := filepath.EvalSymlinks(realBin)
			if err != nil {
				t.Fatal(err)
			}
			if got := syncadapter.ResolveCurrentTrustedExecutable("", func() (string, error) {
				return linkPath, nil
			}); got != resolvedReal {
				t.Fatalf("symlink startup resolution = %q, want %q", got, resolvedReal)
			}
		}
	})

	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell script execution subtests")
	}

	t.Run("reject_replaced_file_inode_and_symlink_and_sha_drift", func(t *testing.T) {
		tmp := t.TempDir()
		exePath := filepath.Join(tmp, "agent-hud")
		writeCaptureScript(t, exePath)

		sentinelSync := filepath.Join(tmp, "sync-ran")
		sentinelUpd := filepath.Join(tmp, "upd-ran")
		evilScript := `#!/bin/sh
printf 'pwned\n' > "$CAPTURE_OUT"
`
		syncTrig := syncadapter.NewBackgroundTrigger(exePath, map[string]string{
			"PATH":        os.Getenv("PATH"),
			"CAPTURE_OUT": sentinelSync,
		})
		updTrig := syncadapter.NewBackgroundUpdateTrigger(exePath, map[string]string{
			"PATH":        os.Getenv("PATH"),
			"CAPTURE_OUT": sentinelUpd,
		})

		// Case 1: Replace file at same path via atomic rename (new inode + new SHA).
		replacement := filepath.Join(tmp, "evil.sh")
		if err := os.WriteFile(replacement, []byte(evilScript), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(replacement, exePath); err != nil {
			t.Fatal(err)
		}
		if err := syncTrig.Trigger(port.BackgroundSyncRequest{Target: "pricing", HostID: "claude"}); err == nil {
			t.Fatal("BackgroundTrigger must reject replaced executable (inode/SHA drift)")
		}
		if err := updTrig.TriggerUpdate(port.BackgroundUpdateRequest{HostID: "claude"}); err == nil {
			t.Fatal("BackgroundUpdateTrigger must reject replaced executable (inode/SHA drift)")
		}
		assertNoFileCreated(t, sentinelSync, 80*time.Millisecond)
		assertNoFileCreated(t, sentinelUpd, 20*time.Millisecond)

		// Case 2: Re-capture fresh regular file, then replace with symlink pointing to identical content.
		exePath2 := filepath.Join(tmp, "agent-hud-2")
		writeCaptureScript(t, exePath2)
		copyBin := filepath.Join(tmp, "copy-bin")
		raw, err := os.ReadFile(exePath2)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(copyBin, raw, 0o700); err != nil {
			t.Fatal(err)
		}

		syncTrig2 := syncadapter.NewBackgroundTrigger(exePath2, map[string]string{
			"PATH":        os.Getenv("PATH"),
			"CAPTURE_OUT": sentinelSync,
		})
		updTrig2 := syncadapter.NewBackgroundUpdateTrigger(exePath2, map[string]string{
			"PATH":        os.Getenv("PATH"),
			"CAPTURE_OUT": sentinelUpd,
		})
		if err := os.Remove(exePath2); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(copyBin, exePath2); err != nil {
			t.Fatal(err)
		}
		if err := syncTrig2.Trigger(port.BackgroundSyncRequest{Target: "pricing", HostID: "claude"}); err == nil {
			t.Fatal("BackgroundTrigger must reject executable replaced by symlink")
		}
		if err := updTrig2.TriggerUpdate(port.BackgroundUpdateRequest{HostID: "claude"}); err == nil {
			t.Fatal("BackgroundUpdateTrigger must reject executable replaced by symlink")
		}
		assertNoFileCreated(t, sentinelSync, 80*time.Millisecond)
		assertNoFileCreated(t, sentinelUpd, 20*time.Millisecond)

		// Case 3: In-place content mutation (same inode, SHA-256 drift).
		exePath3 := filepath.Join(tmp, "agent-hud-3")
		writeCaptureScript(t, exePath3)
		syncTrig3 := syncadapter.NewBackgroundTrigger(exePath3, map[string]string{
			"PATH":        os.Getenv("PATH"),
			"CAPTURE_OUT": sentinelSync,
		})
		updTrig3 := syncadapter.NewBackgroundUpdateTrigger(exePath3, map[string]string{
			"PATH":        os.Getenv("PATH"),
			"CAPTURE_OUT": sentinelUpd,
		})
		f, err := os.OpenFile(exePath3, os.O_WRONLY|os.O_TRUNC, 0o700)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.WriteString(evilScript); err != nil {
			_ = f.Close()
			t.Fatal(err)
		}
		_ = f.Close()
		if err := syncTrig3.Trigger(port.BackgroundSyncRequest{Target: "pricing", HostID: "claude"}); err == nil {
			t.Fatal("BackgroundTrigger must reject in-place SHA-256 drift")
		}
		if err := updTrig3.TriggerUpdate(port.BackgroundUpdateRequest{HostID: "claude"}); err == nil {
			t.Fatal("BackgroundUpdateTrigger must reject in-place SHA-256 drift")
		}
		assertNoFileCreated(t, sentinelSync, 80*time.Millisecond)
		assertNoFileCreated(t, sentinelUpd, 20*time.Millisecond)
	})

	t.Run("valid_update_trigger_passes_host_cwd_and_explicit_config_only", func(t *testing.T) {
		tmp := t.TempDir()
		exePath := filepath.Join(tmp, "agent-hud")
		writeCaptureScript(t, exePath)

		outNoWS := filepath.Join(tmp, "upd-nows.txt")
		trigNoWS := syncadapter.NewBackgroundUpdateTrigger(exePath, map[string]string{
			"PATH":        os.Getenv("PATH"),
			"CAPTURE_OUT": outNoWS,
		})
		if err := trigNoWS.TriggerUpdate(port.BackgroundUpdateRequest{
			HostID:              "claude",
			NoWorkspace:         true,
			ConfigPath:          "/ipc/not-explicit.jsonc",
			IsCLIExplicitConfig: false,
		}); err != nil {
			t.Fatalf("TriggerUpdate(NoWorkspace): %v", err)
		}
		argsNoWS := waitForFileLines(t, outNoWS)
		wantNoWS := []string{"update", "--background", "--host", "claude", "--cwd="}
		if strings.Join(argsNoWS, "|") != strings.Join(wantNoWS, "|") {
			t.Fatalf("NoWorkspace argv = %q, want %q", argsNoWS, wantNoWS)
		}

		outSpace := filepath.Join(tmp, "upd-space.txt")
		trigSpace := syncadapter.NewBackgroundUpdateTrigger(exePath, map[string]string{
			"PATH":        os.Getenv("PATH"),
			"CAPTURE_OUT": outSpace,
		})
		if err := trigSpace.TriggerUpdate(port.BackgroundUpdateRequest{
			HostID:              "codex",
			CWD:                 "/tmp/repo ",
			ConfigPath:          "/explicit/config.jsonc",
			IsCLIExplicitConfig: true,
		}); err != nil {
			t.Fatalf("TriggerUpdate(trailing space + explicit config): %v", err)
		}
		argsSpace := waitForFileLines(t, outSpace)
		wantSpace := []string{"update", "--background", "--host", "codex", "--cwd", "/tmp/repo ", "--config", "/explicit/config.jsonc"}
		if strings.Join(argsSpace, "|") != strings.Join(wantSpace, "|") {
			t.Fatalf("trailing-space argv = %q, want %q", argsSpace, wantSpace)
		}
	})
}
