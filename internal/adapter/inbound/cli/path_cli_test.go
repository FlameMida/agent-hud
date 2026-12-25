package cli_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/FlameMida/agent-hud/internal/adapter/inbound/cli"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/paths"
	"github.com/FlameMida/agent-hud/internal/port"
)

func writeCLIStableBinary(t *testing.T, dataDir, goos, version, publishGenID string) string {
	t.Helper()
	binName := "agent-hud"
	if goos == "windows" {
		binName = "agent-hud.exe"
	}
	binDir := filepath.Join(dataDir, "bin")
	if err := os.MkdirAll(binDir, 0o700); err != nil {
		t.Fatal(err)
	}
	binPath := filepath.Join(binDir, binName)
	content := []byte("#!/bin/sh\necho \"agent-hud " + version + "\"\n")
	if err := os.WriteFile(binPath, content, 0o755); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(content)
	meta := map[string]any{
		"schemaVersion":   1,
		"binaryName":      binName,
		"sha256":          hex.EncodeToString(sum[:]),
		"installedAtUnix": 1700000000,
	}
	if publishGenID != "" {
		meta["publishGenId"] = publishGenID
	}
	raw, _ := json.Marshal(meta)
	if err := os.WriteFile(filepath.Join(binDir, ".agent-hud-managed.json"), append(raw, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
	return binPath
}

func makeCLIPathEnv(home, dataDir string, extra map[string]string) map[string]string {
	env := map[string]string{
		"HOME":                     home,
		"USERPROFILE":              home,
		"LOCALAPPDATA":             filepath.Join(home, "AppData", "Local"),
		"XDG_CONFIG_HOME":          filepath.Join(home, ".config"),
		"XDG_CACHE_HOME":           filepath.Join(home, ".cache"),
		"AGENT_HUD_DATA_DIR":       dataDir,
		"AGENT_HUD_NO_MODIFY_PATH": "",
		"ZDOTDIR":                  "",
		"SHELL":                    "/bin/zsh",
		"PATH":                     "/usr/bin:/bin",
		"PWD":                      home,
	}
	for k, v := range extra {
		env[k] = v
	}
	return env
}

func TestPathCLI_LinuxUserBinAlreadyInPathSkipsRC(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX path CLI test")
	}
	tmp := t.TempDir()
	home := filepath.Join(tmp, "home")
	dataDir := filepath.Join(tmp, "data")
	localBin := filepath.Join(home, ".local", "bin")
	if err := os.MkdirAll(localBin, 0o755); err != nil {
		t.Fatal(err)
	}
	stableBin := writeCLIStableBinary(t, dataDir, "linux", "2.0.2", "1122334455667788")
	env := makeCLIPathEnv(home, dataDir, map[string]string{
		"SHELL": "/bin/bash",
		"PATH":  localBin + ":/usr/bin:/bin",
	})

	runner := cli.NewDefaultRunnerWithOptions(env,
		cli.WithPathOptions(paths.WithPathGOOS("linux"), paths.WithDisallowRealWindowsRegistry()),
		cli.WithBinaryOptions(paths.WithGOOS("linux")),
	)

	var stdout, stderr bytes.Buffer
	code := runner.Run(context.Background(), []string{"path", "install", "--json"}, nil, &stdout, &stderr, env)
	if code != 0 {
		t.Fatalf("path install exit=%d stdout=%s stderr=%s", code, stdout.String(), stderr.String())
	}
	var rep port.PathConfigReport
	if err := json.Unmarshal(stdout.Bytes(), &rep); err != nil {
		t.Fatalf("unmarshal report: %v\n%s", err, stdout.String())
	}
	if !rep.OK || rep.RCAction != "already_in_path" || rep.ReloadRequired {
		t.Fatalf("unexpected report: %+v", rep)
	}
	linkPath := filepath.Join(localBin, "agent-hud")
	target, err := os.Readlink(linkPath)
	if err != nil || target != stableBin {
		t.Fatalf("symlink target=%q err=%v, want %q", target, err, stableBin)
	}
	if _, err := os.Lstat(filepath.Join(home, ".bashrc")); !os.IsNotExist(err) {
		t.Fatalf("expected zero rc file creation, got err=%v", err)
	}
	metaPath := filepath.Join(dataDir, "bin", ".agent-hud-path-managed.json")
	fi, err := os.Lstat(metaPath)
	if err != nil {
		t.Fatalf("expected .agent-hud-path-managed.json: %v", err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Fatalf("metadata perm=%o, want 0600", fi.Mode().Perm())
	}
	var meta struct {
		InstallGenID string `json:"installGenId"`
		BinarySHA256 string `json:"binarySha256"`
	}
	raw, _ := os.ReadFile(metaPath)
	if err := json.Unmarshal(raw, &meta); err != nil || len(meta.InstallGenID) != 16 || len(meta.BinarySHA256) != 64 {
		t.Fatalf("invalid path metadata: %s", string(raw))
	}
}

func TestPathCLI_DarwinZshZDOTDIRBashLoginPrecedenceAndTrailingNewline(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX path CLI test")
	}
	tmp := t.TempDir()
	home := filepath.Join(tmp, "home")
	zdot := filepath.Join(tmp, "zdot dir")
	dataDir := filepath.Join(tmp, "data")
	if err := os.MkdirAll(home, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(zdot, 0o700); err != nil {
		t.Fatal(err)
	}
	_ = writeCLIStableBinary(t, dataDir, "darwin", "2.0.2", "abcdef0123456789")

	// $ZDOTDIR/.zshrc with mode 0600 and NO trailing newline!
	zshrc := filepath.Join(zdot, ".zshrc")
	if err := os.WriteFile(zshrc, []byte("export EXISTING=1"), 0o600); err != nil {
		t.Fatal(err)
	}
	// Existing ~/.bash_login (no ~/.bash_profile) with mode 0644!
	bashLogin := filepath.Join(home, ".bash_login")
	if err := os.WriteFile(bashLogin, []byte("export LOGIN=1\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	envZsh := makeCLIPathEnv(home, dataDir, map[string]string{
		"ZDOTDIR": zdot,
		"SHELL":   "/bin/zsh",
		"PATH":    "/usr/bin:/bin",
	})
	runner := cli.NewDefaultRunnerWithOptions(envZsh,
		cli.WithPathOptions(paths.WithPathGOOS("darwin"), paths.WithDisallowRealWindowsRegistry()),
		cli.WithBinaryOptions(paths.WithGOOS("darwin")),
	)

	// 1st zsh run: prepends newline, keeps 0600, guidance uses escaped real $ZDOTDIR/.zshrc source (NOT echo >>).
	var out1, err1 bytes.Buffer
	if code := runner.Run(context.Background(), []string{"path", "install", "--json"}, nil, &out1, &err1, envZsh); code != 0 {
		t.Fatalf("1st zsh install exit=%d out=%s err=%s", code, out1.String(), err1.String())
	}
	var rep1 port.PathConfigReport
	if err := json.Unmarshal(out1.Bytes(), &rep1); err != nil {
		t.Fatal(err)
	}
	if !rep1.OK || !rep1.ReloadRequired {
		t.Fatalf("expected OK & ReloadRequired=true, got %+v", rep1)
	}
	if !strings.Contains(rep1.PathGuidance, "source ") || !strings.Contains(rep1.PathGuidance, zshrc) || strings.Contains(rep1.PathGuidance, "echo ") {
		t.Fatalf("PathGuidance = %q, want escaped source for %q and no echo >>", rep1.PathGuidance, zshrc)
	}
	rawZsh1, _ := os.ReadFile(zshrc)
	if !strings.HasPrefix(string(rawZsh1), "export EXISTING=1\n# >>> agent-hud >>>\n") {
		t.Fatalf("expected prepended newline before managed block, got:\n%q", string(rawZsh1))
	}
	if fi, _ := os.Stat(zshrc); fi.Mode().Perm() != 0o600 {
		t.Fatalf(".zshrc perm = %o, want preserved 0600", fi.Mode().Perm())
	}

	metaPath := filepath.Join(dataDir, "bin", ".agent-hud-path-managed.json")
	readGen := func() (string, []port.FrozenRCEntry) {
		raw, err := os.ReadFile(metaPath)
		if err != nil {
			t.Fatal(err)
		}
		var doc struct {
			InstallGenID string               `json:"installGenId"`
			RCFiles      []port.FrozenRCEntry `json:"rcFiles"`
		}
		if err := json.Unmarshal(raw, &doc); err != nil {
			t.Fatal(err)
		}
		return doc.InstallGenID, doc.RCFiles
	}
	gen1, rcs1 := readGen()
	if len(rcs1) != 1 || rcs1[0].BlockSHA256 == "" || !rcs1[0].AddedLeadingNewline {
		t.Fatalf("unexpected rcFiles 1: %+v", rcs1)
	}

	// 2nd zsh run: up_to_date, zero byte change, same installGenId.
	var out2, err2 bytes.Buffer
	if code := runner.Run(context.Background(), []string{"path", "install", "--json"}, nil, &out2, &err2, envZsh); code != 0 {
		t.Fatalf("2nd zsh install exit=%d", code)
	}
	var rep2 port.PathConfigReport
	_ = json.Unmarshal(out2.Bytes(), &rep2)
	if rep2.Action != "up_to_date" {
		t.Fatalf("2nd run action = %q, want up_to_date", rep2.Action)
	}
	rawZsh2, _ := os.ReadFile(zshrc)
	if !bytes.Equal(rawZsh1, rawZsh2) {
		t.Fatalf("2nd run altered .zshrc bytes")
	}
	gen2, _ := readGen()
	if gen2 != gen1 {
		t.Fatalf("2nd run rotated installGenId: %q -> %q", gen1, gen2)
	}

	// 3rd run under bash: modifies existing ~/.bash_login (NEVER creates ~/.bash_profile), preserves 0644, merges both rcFiles[].
	envBash := makeCLIPathEnv(home, dataDir, map[string]string{
		"ZDOTDIR": zdot,
		"SHELL":   "/bin/bash",
		"PATH":    "/usr/bin:/bin",
	})
	var out3, err3 bytes.Buffer
	if code := runner.Run(context.Background(), []string{"path", "install", "--json"}, nil, &out3, &err3, envBash); code != 0 {
		t.Fatalf("3rd bash install exit=%d out=%s err=%s", code, out3.String(), err3.String())
	}
	if _, err := os.Lstat(filepath.Join(home, ".bash_profile")); !os.IsNotExist(err) {
		t.Fatalf("macOS bash install must NOT create shadowing ~/.bash_profile when ~/.bash_login exists")
	}
	if fi, _ := os.Stat(bashLogin); fi.Mode().Perm() != 0o644 {
		t.Fatalf(".bash_login perm = %o, want preserved 0644", fi.Mode().Perm())
	}
	_, rcs3 := readGen()
	if len(rcs3) != 2 {
		t.Fatalf("expected 2 merged rcFiles, got %+v", rcs3)
	}
	for _, rc := range rcs3 {
		if len(rc.BlockSHA256) != 64 {
			t.Fatalf("missing blockSha256 in rc entry: %+v", rc)
		}
	}

	// 4th run under sh (new nonexistent ~/.profile) -> created with strict 0600 permissions!
	envSh := makeCLIPathEnv(home, dataDir, map[string]string{
		"SHELL": "/bin/sh",
		"PATH":  "/usr/bin:/bin",
	})
	var out4, err4 bytes.Buffer
	if code := runner.Run(context.Background(), []string{"path", "install", "--json"}, nil, &out4, &err4, envSh); code != 0 {
		t.Fatalf("4th sh install exit=%d out=%s err=%s", code, out4.String(), err4.String())
	}
	profilePath := filepath.Join(home, ".profile")
	fiProf, err := os.Stat(profilePath)
	if err != nil {
		t.Fatalf("expected ~/.profile to be created: %v", err)
	}
	if fiProf.Mode().Perm() != 0o600 {
		t.Fatalf("newly created ~/.profile perm = %o, want strict 0600", fiProf.Mode().Perm())
	}
}

func TestPathCLI_CorruptMarkerMissingBinaryRelativeAndEmptyDataDir(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX path CLI test")
	}
	tmp := t.TempDir()
	home := filepath.Join(tmp, "home")
	dataDir := filepath.Join(tmp, "data")
	if err := os.MkdirAll(home, 0o700); err != nil {
		t.Fatal(err)
	}

	// A. Missing stable binary -> reason="stable_binary_missing", exit 1.
	env := makeCLIPathEnv(home, dataDir, map[string]string{"SHELL": "/bin/bash"})
	runner := cli.NewDefaultRunnerWithOptions(env,
		cli.WithPathOptions(paths.WithPathGOOS("linux"), paths.WithDisallowRealWindowsRegistry()),
		cli.WithBinaryOptions(paths.WithGOOS("linux")),
	)
	var out, errBuf bytes.Buffer
	code := runner.Run(context.Background(), []string{"path", "install", "--json"}, nil, &out, &errBuf, env)
	if code != 1 {
		t.Fatalf("missing binary exit=%d, want 1 (out=%s)", code, out.String())
	}
	var rep port.PathConfigReport
	_ = json.Unmarshal(out.Bytes(), &rep)
	if rep.OK || rep.Action != "failed" || rep.Reason != "stable_binary_missing" {
		t.Fatalf("missing binary rep = %+v", rep)
	}

	// B. Corrupt marker (unclosed start marker and duplicate markers) -> skipped_corrupt_marker, untouched.
	_ = writeCLIStableBinary(t, dataDir, "linux", "2.0.2", "1234567890abcdef")
	bashrc := filepath.Join(home, ".bashrc")
	for _, tc := range []struct {
		name    string
		content string
	}{
		{"unclosed", "export A=1\n# >>> agent-hud >>>\nexport PATH=x\n"},
		{"duplicate", "# >>> agent-hud >>>\na\n# <<< agent-hud <<<\n# >>> agent-hud >>>\nb\n# <<< agent-hud <<<\n"},
	} {
		t.Run("corrupt_"+tc.name, func(t *testing.T) {
			if err := os.WriteFile(bashrc, []byte(tc.content), 0o600); err != nil {
				t.Fatal(err)
			}
			var o, e bytes.Buffer
			c := runner.Run(context.Background(), []string{"path", "install", "--json"}, nil, &o, &e, env)
			if c != 0 {
				t.Fatalf("corrupt marker install exit=%d out=%s", c, o.String())
			}
			var r port.PathConfigReport
			_ = json.Unmarshal(o.Bytes(), &r)
			if r.RCAction != "skipped_corrupt_marker" {
				t.Fatalf("RCAction = %q, want skipped_corrupt_marker (rep=%+v)", r.RCAction, r)
			}
			got, _ := os.ReadFile(bashrc)
			if string(got) != tc.content {
				t.Fatalf("corrupt .bashrc was modified")
			}
		})
	}

	// C. Relative AGENT_HUD_DATA_DIR & C:rel -> reason="invalid_data_dir", exit 1.
	for _, badDir := range []string{"rel/dir", "C:rel"} {
		badEnv := makeCLIPathEnv(home, badDir, map[string]string{
			"XDG_DATA_HOME": filepath.Join(tmp, "fallback-xdg"),
		})
		badRunner := cli.NewDefaultRunnerWithOptions(badEnv,
			cli.WithPathOptions(paths.WithPathGOOS("linux"), paths.WithDisallowRealWindowsRegistry()),
			cli.WithBinaryOptions(paths.WithGOOS("linux")),
		)
		var o, e bytes.Buffer
		c := badRunner.Run(context.Background(), []string{"path", "install", "--json"}, nil, &o, &e, badEnv)
		if c != 1 {
			t.Fatalf("bad data dir %q exit=%d, want 1 (out=%s)", badDir, c, o.String())
		}
		var r port.PathConfigReport
		_ = json.Unmarshal(o.Bytes(), &r)
		if r.OK || r.Action != "failed" || r.Reason != "invalid_data_dir" {
			t.Fatalf("bad data dir %q rep=%+v, want invalid_data_dir", badDir, r)
		}
	}
}

func TestPathCLI_NoModifyPathOptOutDoesNotBlockExplicitUninstall(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX path CLI test")
	}
	tmp := t.TempDir()
	home := filepath.Join(tmp, "home")
	dataDir := filepath.Join(tmp, "data")
	if err := os.MkdirAll(home, 0o700); err != nil {
		t.Fatal(err)
	}
	_ = writeCLIStableBinary(t, dataDir, "darwin", "2.0.2", "deadbeefcafebabe")

	env := makeCLIPathEnv(home, dataDir, map[string]string{"SHELL": "/bin/zsh"})
	runner := cli.NewDefaultRunnerWithOptions(env,
		cli.WithPathOptions(paths.WithPathGOOS("darwin"), paths.WithDisallowRealWindowsRegistry()),
		cli.WithBinaryOptions(paths.WithGOOS("darwin")),
	)

	// 1. --no-modify-path -> opt_out, exit 0, zero disk write.
	var out1, err1 bytes.Buffer
	if code := runner.Run(context.Background(), []string{"path", "install", "--no-modify-path", "--json"}, nil, &out1, &err1, env); code != 0 {
		t.Fatalf("opt-out flag exit=%d out=%s err=%s", code, out1.String(), err1.String())
	}
	var rep1 port.PathConfigReport
	_ = json.Unmarshal(out1.Bytes(), &rep1)
	if !rep1.OK || rep1.Action != "skipped" || rep1.Reason != "opt_out" {
		t.Fatalf("opt-out rep = %+v", rep1)
	}
	if _, err := os.Lstat(filepath.Join(home, ".local", "bin", "agent-hud")); !os.IsNotExist(err) {
		t.Fatalf("opt-out created symlink")
	}
	if _, err := os.Lstat(filepath.Join(home, ".zshrc")); !os.IsNotExist(err) {
		t.Fatalf("opt-out created .zshrc")
	}

	// 2. AGENT_HUD_NO_MODIFY_PATH=1 -> opt_out, exit 0, zero disk write.
	optOutEnv := makeCLIPathEnv(home, dataDir, map[string]string{
		"SHELL":                    "/bin/zsh",
		"AGENT_HUD_NO_MODIFY_PATH": "1",
	})
	var out2, err2 bytes.Buffer
	if code := runner.Run(context.Background(), []string{"path", "install", "--json"}, nil, &out2, &err2, optOutEnv); code != 0 {
		t.Fatalf("opt-out env exit=%d", code)
	}
	var rep2 port.PathConfigReport
	_ = json.Unmarshal(out2.Bytes(), &rep2)
	if !rep2.OK || rep2.Action != "skipped" || rep2.Reason != "opt_out" {
		t.Fatalf("opt-out env rep = %+v", rep2)
	}

	// 3. Normal install, then uninstall with AGENT_HUD_NO_MODIFY_PATH=1 -> MUST still uninstall!
	var out3, err3 bytes.Buffer
	if code := runner.Run(context.Background(), []string{"path", "install", "--json"}, nil, &out3, &err3, env); code != 0 {
		t.Fatalf("normal install exit=%d out=%s err=%s", code, out3.String(), err3.String())
	}
	var out4, err4 bytes.Buffer
	if code := runner.Run(context.Background(), []string{"path", "uninstall", "--json"}, nil, &out4, &err4, optOutEnv); code != 0 {
		t.Fatalf("uninstall under AGENT_HUD_NO_MODIFY_PATH=1 exit=%d out=%s err=%s", code, out4.String(), err4.String())
	}
	var rep4 port.PathConfigReport
	_ = json.Unmarshal(out4.Bytes(), &rep4)
	if !rep4.OK || rep4.Action != "removed" {
		t.Fatalf("explicit uninstall must not be blocked by AGENT_HUD_NO_MODIFY_PATH=1, got %+v", rep4)
	}
	if _, err := os.Lstat(filepath.Join(home, ".local", "bin", "agent-hud")); !os.IsNotExist(err) {
		t.Fatalf("symlink still exists after uninstall")
	}

	// 4. Invalid args with --json -> exit 2, single-line JSON error envelope on stdout, empty stderr.
	for _, badArgs := range [][]string{
		{"path", "--json"},
		{"path", "unknown", "--json"},
		{"path", "status", "--no-modify-path", "--json"},
		{"path", "uninstall", "--no-modify-path", "--json"},
		{"path", "install", "extra-arg", "--json"},
		{"path", "install", "--bogus", "--json"},
	} {
		var o, e bytes.Buffer
		c := runner.Run(context.Background(), badArgs, nil, &o, &e, env)
		if c != 2 {
			t.Fatalf("args %v exit=%d, want 2 (out=%s err=%s)", badArgs, c, o.String(), e.String())
		}
		if e.Len() != 0 {
			t.Fatalf("args %v wrote to stderr in --json mode: %q", badArgs, e.String())
		}
		lines := strings.Split(strings.TrimSpace(o.String()), "\n")
		if len(lines) != 1 {
			t.Fatalf("args %v expected single-line JSON envelope, got %q", badArgs, o.String())
		}
		var envObj map[string]any
		if err := json.Unmarshal([]byte(lines[0]), &envObj); err != nil || envObj["ok"] != false || envObj["errorCode"] != "invalid_args" {
			t.Fatalf("args %v bad error envelope: %s", badArgs, lines[0])
		}
	}
}
