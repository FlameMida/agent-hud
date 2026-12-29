package cli_test

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/FlameMida/agent-hud/internal/adapter/inbound/cli"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/paths"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/update"
	"github.com/FlameMida/agent-hud/internal/domain/semver"
	"github.com/FlameMida/agent-hud/internal/port"
)

func nextPatchVersionForTest(t *testing.T, cur string) string {
	t.Helper()
	v, ok := semver.Parse(cur)
	if !ok {
		t.Fatalf("cli.Version %q is not valid semver", cur)
	}
	return fmt.Sprintf("%d.%d.%d", v.Major, v.Minor, v.Patch+1)
}

func buildUpdateTestTarGz(t *testing.T, files map[string][]byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	gw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gw)
	for name, body := range files {
		hdr := &tar.Header{Name: name, Mode: 0o755, Size: int64(len(body))}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(body); err != nil {
			t.Fatal(err)
		}
	}
	_ = tw.Close()
	_ = gw.Close()
	return buf.Bytes()
}

func TestCLIUpdate_MutualExclusionAndE2ESilentUpdate(t *testing.T) {
	validSHA := strings.Repeat("a", 64)

	// 1. Full mutual exclusion & mandatory parameter matrix -> exit 2, single-line JSON envelope, empty stderr!
	t.Run("mutual_exclusion_and_mandatory_args_exit_2", func(t *testing.T) {
		tmp := t.TempDir()
		env := map[string]string{
			"HOME":               tmp,
			"AGENT_HUD_DATA_DIR": filepath.Join(tmp, "data"),
			"XDG_CACHE_HOME":     filepath.Join(tmp, "cache"),
			"XDG_CONFIG_HOME":    filepath.Join(tmp, "cfg"),
		}
		runner := cli.NewDefaultRunnerWithOptions(env, cli.WithPathOptions(
			paths.WithWinEnvPathStore(paths.NewMemoryWinEnvPathStore("", paths.WinRegExpandSZ)),
			paths.WithDisallowRealWindowsRegistry(),
		))

		badCases := [][]string{
			{"update", "--background", "--force", "--json"},
			{"update", "--post-apply", "--check", "--expected-version", "2.0.3", "--expected-sha256", validSHA, "--json"},
			{"update", "--post-apply", "--offline", "--expected-version", "2.0.3", "--expected-sha256", validSHA, "--json"},
			{"update", "--expected-sha256", validSHA, "--json"},
			{"update", "--post-apply", "--json"},
			{"update", "--post-apply", "--expected-sha256", validSHA, "--json"},
			{"update", "--post-apply", "--expected-version", "not-a-semver", "--expected-sha256", validSHA, "--json"},
			{"update", "--post-apply", "--expected-version", "2.0.3", "--json"},
			{"update", "--post-apply", "--expected-version", "2.0.3", "--expected-sha256", "not-hex", "--json"},
			{"update", "--host", "invalidhost", "--json"},
		}
		for _, args := range badCases {
			var out, errBuf bytes.Buffer
			code := runner.Run(context.Background(), args, strings.NewReader(""), &out, &errBuf, env)
			if code != 2 {
				t.Fatalf("args=%v exit=%d, want 2; stdout=%s stderr=%s", args, code, out.String(), errBuf.String())
			}
			if errBuf.Len() != 0 {
				t.Fatalf("args=%v expected empty stderr in --json mode, got %q", args, errBuf.String())
			}
			trimmed := strings.TrimSpace(out.String())
			if strings.Contains(trimmed, "\n") {
				t.Fatalf("args=%v expected single-line JSON error envelope, got:\n%s", args, trimmed)
			}
			var envObj map[string]any
			if err := json.Unmarshal([]byte(trimmed), &envObj); err != nil || envObj["ok"] != false {
				t.Fatalf("args=%v invalid JSON error envelope: %q err=%v", args, trimmed, err)
			}
		}
	})

	// 2. Real E2E Stage 1 -> Stage 2 -> Stage 3 with local httptest.Server & real executable stub script!
	t.Run("e2e_stage1_stage2_stage3_local_server", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("POSIX executable shell stub E2E runs on Unix")
		}
		tmp := t.TempDir()
		dd := filepath.Join(tmp, "data")
		cd := filepath.Join(tmp, "cache")
		cfgDir := filepath.Join(tmp, "cfg")
		binDir := filepath.Join(dd, "bin")
		_ = os.MkdirAll(binDir, 0o700)

		curVer := strings.TrimPrefix(strings.TrimSpace(cli.Version), "v")
		nextVer := nextPatchVersionForTest(t, curVer)

		// Pre-install managed stub binary matching current cli.Version.
		oldBin := []byte(fmt.Sprintf("#!/bin/sh\necho 'agent-hud %s'\n", curVer))
		oldSum := sha256.Sum256(oldBin)
		oldSHA := hex.EncodeToString(oldSum[:])
		bp := filepath.Join(binDir, "agent-hud")
		_ = os.WriteFile(bp, oldBin, 0o755)
		mb, _ := json.Marshal(paths.ManagedBinaryMetadata{
			SchemaVersion: 1, BinaryName: "agent-hud", SHA256: oldSHA, InstalledAtUnix: 1700000000, PublishGenID: "1111111111111111",
		})
		_ = os.WriteFile(filepath.Join(binDir, ".agent-hud-managed.json"), mb, 0o600)

		// New nextVer stub binary handles both `--version` and `update --post-apply ... --json`!
		newBin := []byte(fmt.Sprintf(`#!/bin/sh
if [ "$1" = "--version" ]; then
  echo "agent-hud %s"
  exit 0
fi
if [ "$1" = "update" ] && [ "$2" = "--post-apply" ]; then
  echo '{"ok":true,"action":"post_applied","currentVersion":"%s","postApplyActions":[{"id":"daemon.recycle","status":"skipped"}]}'
  exit 0
fi
exit 1
`, nextVer, nextVer))
		newSum := sha256.Sum256(newBin)
		newSHA := hex.EncodeToString(newSum[:])
		archiveBytes := buildUpdateTestTarGz(t, map[string][]byte{
			"LICENSE":   []byte("GPL-3.0\n"),
			"README.md": []byte("# agent-hud\n"),
			"agent-hud": newBin,
		})
		arcSum := sha256.Sum256(archiveBytes)
		arcSHA := hex.EncodeToString(arcSum[:])
		arcAsset := fmt.Sprintf("agent-hud-v%s-%s-%s.tar.gz", nextVer, runtime.GOOS, runtime.GOARCH)
		rawAsset := fmt.Sprintf("agent-hud-%s-%s", runtime.GOOS, runtime.GOARCH)

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/releases/latest":
				w.Header().Set("Location", "/releases/tag/v"+nextVer)
				w.WriteHeader(http.StatusFound)
			case "/releases/download/v" + nextVer + "/checksums.txt":
				w.WriteHeader(http.StatusOK)
				_, _ = fmt.Fprintf(w, "%s  %s\n%s  %s\n", arcSHA, arcAsset, newSHA, rawAsset)
			case "/releases/download/v" + nextVer + "/" + arcAsset:
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write(archiveBytes)
			default:
				http.NotFound(w, r)
			}
		}))
		defer srv.Close()

		u, _ := url.Parse(srv.URL)
		env := map[string]string{
			"HOME":               tmp,
			"AGENT_HUD_DATA_DIR": dd,
			"XDG_CACHE_HOME":     cd,
			"XDG_CONFIG_HOME":    cfgDir,
			"AGENT_HUD_MIRRORS":  "",
		}
		runner := cli.NewDefaultRunnerWithOptions(env,
			cli.WithPathOptions(
				paths.WithWinEnvPathStore(paths.NewMemoryWinEnvPathStore("", paths.WinRegExpandSZ)),
				paths.WithDisallowRealWindowsRegistry(),
			),
			cli.WithUpdateFetcherOptions(
				update.WithBaseURL(srv.URL),
				update.WithAllowedHosts(u.Hostname()),
				update.WithAllowHTTPForTest(true),
			),
		)

		var out, errBuf bytes.Buffer
		code := runner.Run(context.Background(), []string{"update", "--json"}, strings.NewReader(""), &out, &errBuf, env)
		if code != 0 {
			t.Fatalf("E2E update --json failed: code=%d stderr=%s stdout=%s", code, errBuf.String(), out.String())
		}
		var rep port.UpdateReport
		if err := json.Unmarshal(out.Bytes(), &rep); err != nil {
			t.Fatalf("unmarshal update report: %v\n%s", err, out.String())
		}
		if !rep.OK || rep.Action != "updated" || rep.CurrentVersion != nextVer || rep.PreviousVersion != curVer || rep.DownloadSource != "official" {
			t.Fatalf("unexpected E2E UpdateReport: %+v (want prev=%s cur=%s)", rep, curVer, nextVer)
		}
		if len(rep.PostApplyActions) == 0 || rep.PostApplyActions[0].ID != "daemon.recycle" {
			t.Fatalf("expected Stage 3 postApplyActions from new binary, got %+v", rep.PostApplyActions)
		}
		// Verify new binary on disk!
		gotBytes, _ := os.ReadFile(bp)
		if !bytes.Equal(gotBytes, newBin) {
			t.Fatalf("stable binary on disk was not updated to v%s!", nextVer)
		}
	})
}
