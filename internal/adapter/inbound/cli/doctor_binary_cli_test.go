package cli_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/FlameMida/agent-hud/internal/adapter/inbound/cli"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/paths"
	"github.com/FlameMida/agent-hud/internal/app"
	"github.com/FlameMida/agent-hud/internal/port"
)

type fakeSecretSettingsStore struct{}

func (f fakeSecretSettingsStore) Wire(host, binaryPath string, replace bool) (port.WireResult, error) {
	return port.WireResult{}, errors.New("not used")
}

func (f fakeSecretSettingsStore) WireWithOptions(host, binaryPath string, opts port.WireOptions) (port.WireResult, error) {
	return port.WireResult{}, errors.New("pi wire failed at /Users/alice@example.com/pi-pkg token=sk-cli-secret-999 agy-0123456789ab")
}

func (f fakeSecretSettingsStore) Unwire(host string) (port.UnwireResult, error) {
	return port.UnwireResult{}, errors.New("not used")
}

func (f fakeSecretSettingsStore) Inspect(host string) (port.HostWireStatus, error) {
	if host == "pi" {
		return port.HostWireStatus{
			Host:          "pi",
			Detected:      true,
			Wired:         false,
			Ownership:     "owned",
			SettingsPath:  "/Users/alice@example.com/.pi/agent/settings.json",
			StatusMessage: "missing package /Users/alice@example.com/pi-pkg",
		}, nil
	}
	return port.HostWireStatus{Host: host}, nil
}

func TestDoctorAndDoctorFixJSONRedactionExplicitBooleansAndErrorEnvelope(t *testing.T) {
	tmp := t.TempDir()
	wsDir := filepath.Join(tmp, "ws")
	if err := os.MkdirAll(wsDir, 0o700); err != nil {
		t.Fatal(err)
	}
	env := map[string]string{
		"HOME":                       tmp,
		"XDG_CONFIG_HOME":            filepath.Join(tmp, "cfg"),
		"XDG_CACHE_HOME":             filepath.Join(tmp, "cache"),
		"XDG_DATA_HOME":              filepath.Join(tmp, "data"),
		"CLAUDE_CONFIG_DIR":          filepath.Join(tmp, "claude"),
		"ANTIGRAVITY_CLI_CONFIG_DIR": filepath.Join(tmp, "agy"),
		"ANTIGRAVITY_HOOKS_PATH":     filepath.Join(tmp, "agy-hooks", "hooks.json"),
		"ANTIGRAVITY_SKILLS_DIR":     filepath.Join(tmp, "agy-skills"),
		"CODEX_HOME":                 filepath.Join(tmp, "codex"),
		"PI_CODING_AGENT_DIR":        filepath.Join(tmp, "pi"),
		"AGENT_HUD_SOCKET":           newTestCLISocketPath(t, "ahdoc"),
		"SHELL":                      "/bin/zsh",
		"PATH":                       "/usr/bin:/bin",
		"PWD":                        wsDir,
	}

	// 1. doctor --host all --json outputs binary status, explicit boolean keys, and non-null securityWarnings.
	var out, errBuf bytes.Buffer
	code := cli.Run(context.Background(), []string{"doctor", "--host", "all", "--cwd", wsDir, "--json"}, nil, &out, &errBuf, env)
	if code != 0 {
		t.Fatalf("doctor --host all --json exit = %d, want 0 (stdout=%s stderr=%s)", code, out.String(), errBuf.String())
	}
	var rawDoc map[string]any
	if err := json.Unmarshal(out.Bytes(), &rawDoc); err != nil {
		t.Fatalf("unmarshal doctor JSON: %v (raw=%s)", err, out.String())
	}
	binVal, ok := rawDoc["binary"].(map[string]any)
	if !ok || binVal == nil {
		t.Fatalf("doctor JSON missing binary field: %s", out.String())
	}
	for _, k := range []string{"stablePath", "stableExists", "inPath", "stableDirInPath", "pathShadowed", "shell"} {
		if _, exists := binVal[k]; !exists {
			t.Fatalf("doctor binary missing key %q: %v", k, binVal)
		}
	}
	if sw, ok := rawDoc["securityWarnings"].([]any); !ok || sw == nil {
		t.Fatalf("doctor securityWarnings = %#v, want non-nil array", rawDoc["securityWarnings"])
	}
	hosts, ok := rawDoc["hosts"].([]any)
	if !ok || len(hosts) != 4 {
		t.Fatalf("doctor hosts len = %d, want 4", len(hosts))
	}
	for _, item := range hosts {
		hm := item.(map[string]any)
		for _, bk := range []string{"foreignOwner", "hooksWired", "wireStatePresent", "wireStateDrift"} {
			if _, exists := hm[bk]; !exists {
				t.Fatalf("doctor host %v missing explicit boolean key %q", hm["host"], bk)
			}
		}
	}

	// 2. doctor --fix --json redacts sensitive tokens, emails, and Pi package paths (including outer actions[].message).
	fakeStore := fakeSecretSettingsStore{}
	docSvc := app.NewDoctorService("1.0.0", nil, nil, fakeStore)
	repSvc := app.NewRepairService("1.0.0", "/usr/local/bin/agent-hud", nil, fakeStore, docSvc, nil, nil)
	runner := cli.NewRunner(cli.Deps{
		Doctor: docSvc,
		Repair: repSvc,
	})
	out.Reset()
	errBuf.Reset()
	code = runner.Run(context.Background(), []string{"doctor", "--fix", "--host", "pi", "--json"}, nil, &out, &errBuf, env)
	if code != 1 {
		t.Fatalf("doctor --fix --json expected exit 1 on failed repair, got %d (stdout=%s stderr=%s)", code, out.String(), errBuf.String())
	}
	rawFixStr := out.String()
	for _, secret := range []string{"alice@example.com", "sk-cli-secret-999", "agy-0123456789ab"} {
		if strings.Contains(rawFixStr, secret) {
			t.Fatalf("doctor --fix --json leaked %q in output: %s", secret, rawFixStr)
		}
	}
	var rawFix map[string]any
	if err := json.Unmarshal(out.Bytes(), &rawFix); err != nil {
		t.Fatalf("unmarshal repair JSON: %v (raw=%s)", err, rawFixStr)
	}

	// 3. doctor --bad-flag --json exits 2, stdout is single-line JSON error envelope, stderr is empty.
	out.Reset()
	errBuf.Reset()
	code = cli.Run(context.Background(), []string{"doctor", "--bad-flag", "--json"}, nil, &out, &errBuf, env)
	if code != 2 {
		t.Fatalf("doctor --bad-flag --json exit = %d, want 2 (stdout=%q stderr=%q)", code, out.String(), errBuf.String())
	}
	if errBuf.Len() != 0 {
		t.Fatalf("doctor --bad-flag --json stderr = %q, want empty", errBuf.String())
	}
	trimmedOut := strings.TrimSuffix(out.String(), "\n")
	if trimmedOut == "" || strings.Contains(trimmedOut, "\n") {
		t.Fatalf("doctor --bad-flag --json stdout is not single-line JSON: %q", out.String())
	}
	var envObj map[string]any
	if err := json.Unmarshal([]byte(trimmedOut), &envObj); err != nil {
		t.Fatalf("unmarshal error envelope: %v (raw=%q)", err, trimmedOut)
	}
	if envObj["ok"] != false || envObj["errorCode"] != "invalid_args" {
		t.Fatalf("unexpected error envelope: %v", envObj)
	}
	if msg, _ := envObj["error"].(string); msg == "" {
		t.Fatalf("error envelope missing message: %v", envObj)
	}
}

func sha256HexBytes(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func TestCLIDoctor_ZeroNetworkUpdateSummaryAndManagedPathStatus(t *testing.T) {
	tmp := t.TempDir()
	wsDir := filepath.Join(tmp, "ws")
	if err := os.MkdirAll(wsDir, 0o700); err != nil {
		t.Fatal(err)
	}
	cfgHome := filepath.Join(tmp, "cfg")
	cacheHome := filepath.Join(tmp, "cache")
	dataHome := filepath.Join(tmp, "data")
	env := map[string]string{
		"HOME":                       tmp,
		"XDG_CONFIG_HOME":            cfgHome,
		"XDG_CACHE_HOME":             cacheHome,
		"XDG_DATA_HOME":              dataHome,
		"CLAUDE_CONFIG_DIR":          filepath.Join(tmp, "claude"),
		"ANTIGRAVITY_CLI_CONFIG_DIR": filepath.Join(tmp, "agy"),
		"ANTIGRAVITY_HOOKS_PATH":     filepath.Join(tmp, "agy-hooks", "hooks.json"),
		"ANTIGRAVITY_SKILLS_DIR":     filepath.Join(tmp, "agy-skills"),
		"CODEX_HOME":                 filepath.Join(tmp, "codex"),
		"PI_CODING_AGENT_DIR":        filepath.Join(tmp, "pi"),
		"AGENT_HUD_SOCKET":           newTestCLISocketPath(t, "ahdocu"),
		"SHELL":                      "/bin/zsh",
		"PATH":                       "/usr/bin:/bin",
		"PWD":                        wsDir,
	}

	// Preset stable binary + managed metadata + registered path manifest with DELETED symlink.
	dataDir := paths.DataDir(env)
	binDir := filepath.Join(dataDir, "bin")
	if err := os.MkdirAll(binDir, 0o700); err != nil {
		t.Fatal(err)
	}
	binName := "agent-hud"
	if runtime.GOOS == "windows" {
		binName = "agent-hud.exe"
	}
	stableBin := filepath.Join(binDir, binName)
	binContent := []byte("#!/bin/sh\necho agent-hud 2.0.2\n")
	if err := os.WriteFile(stableBin, binContent, 0o755); err != nil {
		t.Fatal(err)
	}
	binSHA := sha256HexBytes(binContent)
	if err := os.WriteFile(filepath.Join(binDir, ".agent-hud-managed.json"), []byte(`{"schemaVersion":1,"binaryName":"`+binName+`","sha256":"`+binSHA+`","publishGenId":"1111222233334444","installedAtUnix":1700000000}`), 0o600); err != nil {
		t.Fatal(err)
	}
	symlinkPath := filepath.Join(tmp, ".local", "bin", "agent-hud")
	if err := os.WriteFile(filepath.Join(binDir, ".agent-hud-path-managed.json"), []byte(`{"schemaVersion":1,"installGenId":"aaaabbbbccccdddd","binarySha256":"`+binSHA+`","binaryPublishGenId":"1111222233334444","goos":"`+runtime.GOOS+`","symlinkPath":"`+filepath.ToSlash(symlinkPath)+`","symlinkTarget":"`+filepath.ToSlash(stableBin)+`","rcFiles":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}

	curVer := strings.TrimPrefix(strings.TrimSpace(cli.Version), "v")
	nextVer := nextPatchVersionForTest(t, curVer)

	// Preset cached <CacheDir>/sync-state/update.json with latestVersion=nextVer (and a secret in lastError to verify redaction).
	cacheDir := paths.CacheDir(env)
	syncDir := filepath.Join(cacheDir, "sync-state")
	if err := os.MkdirAll(syncDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(syncDir, "update.json"), []byte(`{"schemaVersion":1,"lastCheckUnix":1700000000,"nextAllowedUnix":1700086400,"currentVersion":"`+curVer+`","latestVersion":"`+nextVer+`","lastAction":"update_available","lastError":"token=sk-doc-secret-123 user=alice@example.com"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	winMem := paths.NewMemoryWinEnvPathStore("", paths.WinRegExpandSZ)
	runner := cli.NewDefaultRunnerWithOptions(env, cli.WithPathOptions(paths.WithWinEnvPathStore(winMem), paths.WithDisallowRealWindowsRegistry()))

	var out, errBuf bytes.Buffer
	code := runner.Run(context.Background(), []string{"doctor", "--host", "all", "--cwd", wsDir, "--json"}, nil, &out, &errBuf, env)
	if code != 0 {
		t.Fatalf("doctor --json exit = %d, want 0 (stdout=%s stderr=%s)", code, out.String(), errBuf.String())
	}

	// Zero-write check: no flock files or new state directories created.
	for _, forbidden := range []string{
		filepath.Join(syncDir, "update.flock"),
		filepath.Join(dataDir, "lifecycle-data.flock"),
		filepath.Join(binDir, "lifecycle-binary.flock"),
		filepath.Join(binDir, "agent-hud-publish.flock"),
		filepath.Join(cacheDir, "lifecycle-cache.flock"),
		filepath.Join(tmp, ".local", "state"),
	} {
		if _, err := os.Lstat(forbidden); err == nil {
			t.Fatalf("doctor --json must be strictly zero-write, but created %s", forbidden)
		}
	}

	// Redaction check.
	for _, secret := range []string{"sk-doc-secret-123", "alice@example.com"} {
		if strings.Contains(out.String(), secret) {
			t.Fatalf("doctor --json leaked %q: %s", secret, out.String())
		}
	}

	var rep port.DoctorReport
	if err := json.Unmarshal(out.Bytes(), &rep); err != nil {
		t.Fatalf("unmarshal DoctorReport: %v (raw=%s)", err, out.String())
	}
	if rep.Binary == nil {
		t.Fatalf("DoctorReport.Binary is nil")
	}
	if runtime.GOOS != "windows" && rep.Binary.ManagedSymlinkStatus != "missing" {
		t.Fatalf("binary.managedSymlinkStatus = %q, want missing", rep.Binary.ManagedSymlinkStatus)
	}
	if rep.Update == nil {
		t.Fatalf("DoctorReport.Update is nil; expected cached update summary")
	}
	if rep.Update.LatestVersion != nextVer || !rep.Update.UpdateAvailable {
		t.Fatalf("DoctorReport.Update = %+v, want latestVersion=%s updateAvailable=true", *rep.Update, nextVer)
	}

	// Three manual recovery boundaries -> read-only redacted binary.publishLockWarning.
	boundaryCases := []struct {
		name  string
		setup func(t *testing.T, binDir string)
	}{
		{
			name: "zero_byte_lock_unknown",
			setup: func(t *testing.T, bDir string) {
				if err := os.WriteFile(filepath.Join(bDir, "agent-hud.lock"), nil, 0o600); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "legacy_dead_lock_with_open_tx",
			setup: func(t *testing.T, bDir string) {
				if err := os.WriteFile(filepath.Join(bDir, "agent-hud.lock"), []byte("pid=99999999\n"), 0o600); err != nil {
					t.Fatal(err)
				}
				tmpName := ".agent-hud.upd.1700000000.99999999.abcd"
				if runtime.GOOS == "windows" {
					tmpName += ".exe"
				}
				txJSON := `{"schemaVersion":1,"txId":"0123456789abcdef","pid":99999999,"state":"prepared","targetName":"` + binName + `","oldName":"","tmpName":"` + tmpName + `","oldSha256":"","newSha256":"` + binSHA + `","newPublishGenId":"fedcba9876543210","newVersion":"` + nextVer + `","createdAtUnix":1700000000}`
				if err := os.WriteFile(filepath.Join(bDir, ".agent-hud-publish-tx.json"), []byte(txJSON), 0o600); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "corrupt_gen_invalidated_no_lock_no_tx",
			setup: func(t *testing.T, bDir string) {
				if err := os.WriteFile(filepath.Join(bDir, ".agent-hud-gen-invalidated.json"), []byte("{corrupt"), 0o600); err != nil {
					t.Fatal(err)
				}
			},
		},
	}

	for _, tc := range boundaryCases {
		t.Run(tc.name, func(t *testing.T) {
			bTmp := t.TempDir()
			bEnv := map[string]string{
				"HOME":             bTmp,
				"XDG_CONFIG_HOME":  filepath.Join(bTmp, "cfg"),
				"XDG_CACHE_HOME":   filepath.Join(bTmp, "cache"),
				"XDG_DATA_HOME":    filepath.Join(bTmp, "data"),
				"AGENT_HUD_SOCKET": newTestCLISocketPath(t, "ahb"),
				"PATH":             "/usr/bin:/bin",
			}
			bDir := filepath.Join(paths.DataDir(bEnv), "bin")
			if err := os.MkdirAll(bDir, 0o700); err != nil {
				t.Fatal(err)
			}
			tc.setup(t, bDir)

			r := cli.NewDefaultRunnerWithOptions(bEnv, cli.WithPathOptions(paths.WithWinEnvPathStore(paths.NewMemoryWinEnvPathStore("", paths.WinRegExpandSZ)), paths.WithDisallowRealWindowsRegistry()))
			var bOut, bErr bytes.Buffer
			bCode := r.Run(context.Background(), []string{"doctor", "--json"}, nil, &bOut, &bErr, bEnv)
			if bCode != 0 {
				t.Fatalf("doctor --json (%s) exit = %d, want 0 (out=%s err=%s)", tc.name, bCode, bOut.String(), bErr.String())
			}
			var bRep port.DoctorReport
			if err := json.Unmarshal(bOut.Bytes(), &bRep); err != nil {
				t.Fatalf("unmarshal (%s): %v", tc.name, err)
			}
			if bRep.Binary == nil || strings.TrimSpace(bRep.Binary.PublishLockWarning) == "" {
				t.Fatalf("%s: expected non-empty binary.publishLockWarning, got %+v", tc.name, bRep.Binary)
			}
			// Must remain strictly read-only (no flock created).
			if _, err := os.Lstat(filepath.Join(bDir, "agent-hud-publish.flock")); err == nil {
				t.Fatalf("%s: doctor --json created publish.flock", tc.name)
			}
		})
	}
}
