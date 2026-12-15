package sync_test

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	syncadapter "github.com/FlameMida/agent-hud/internal/adapter/outbound/sync"
	"github.com/FlameMida/agent-hud/internal/port"
)

func waitForFileLines(t *testing.T, path string) []string {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		raw, err := os.ReadFile(path)
		if err == nil && len(raw) > 0 {
			s := strings.TrimRight(string(raw), "\n")
			if s != "" {
				return strings.Split(s, "\n")
			}
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for captured argv file %s", path)
	return nil
}

func TestBackgroundSyncNoWorkspaceExplicitEmptyCWDAndRawTrailingSpace(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell script helper test")
	}
	tmp := t.TempDir()
	outNoWS := filepath.Join(tmp, "argv-nows.txt")
	outSpace := filepath.Join(tmp, "argv-space.txt")
	scriptPath := filepath.Join(tmp, "capture-args.sh")
	script := `#!/bin/sh
for a in "$@"; do
  printf '%s\n' "$a"
done > "$CAPTURE_OUT.tmp"
mv "$CAPTURE_OUT.tmp" "$CAPTURE_OUT"
`
	if err := os.WriteFile(scriptPath, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}

	// 1. NoWorkspace=true MUST pass explicit "--cwd=" without literal quotes.
	trigNoWS := syncadapter.NewBackgroundTrigger(scriptPath, map[string]string{
		"PATH":        os.Getenv("PATH"),
		"CAPTURE_OUT": outNoWS,
	})
	if err := trigNoWS.Trigger(port.BackgroundSyncRequest{
		Target:      "pricing",
		CWD:         "",
		NoWorkspace: true,
		HostID:      "codex",
	}); err != nil {
		t.Fatalf("Trigger NoWorkspace: %v", err)
	}
	argsNoWS := waitForFileLines(t, outNoWS)
	foundEmptyFlag := false
	for _, a := range argsNoWS {
		if a == "--cwd=" {
			foundEmptyFlag = true
		}
		if strings.Contains(a, `"`) {
			t.Fatalf("argv must not contain literal quotes: %q", a)
		}
	}
	if !foundEmptyFlag {
		t.Fatalf("NoWorkspace=true must pass explicit --cwd=, got argv=%q", argsNoWS)
	}

	// 2. Non-empty CWD with trailing space "/tmp/repo " MUST be passed verbatim without TrimSpace.
	trigSpace := syncadapter.NewBackgroundTrigger(scriptPath, map[string]string{
		"PATH":        os.Getenv("PATH"),
		"CAPTURE_OUT": outSpace,
	})
	if err := trigSpace.Trigger(port.BackgroundSyncRequest{
		Target: "pricing",
		CWD:    "/tmp/repo ",
		HostID: "codex",
	}); err != nil {
		t.Fatalf("Trigger trailing-space: %v", err)
	}
	argsSpace := waitForFileLines(t, outSpace)
	foundSpaceCWD := false
	for i := 0; i < len(argsSpace)-1; i++ {
		if argsSpace[i] == "--cwd" && argsSpace[i+1] == "/tmp/repo " {
			foundSpaceCWD = true
		}
	}
	if !foundSpaceCWD {
		t.Fatalf("trailing-space CWD not preserved verbatim in argv: %q", argsSpace)
	}
}
