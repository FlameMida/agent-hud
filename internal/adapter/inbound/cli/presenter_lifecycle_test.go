package cli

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
	"time"

	agenthud "github.com/FlameMida/agent-hud"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/i18n"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/jsonc"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/paths"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/settings"
	updateadapter "github.com/FlameMida/agent-hud/internal/adapter/outbound/update"
	"github.com/FlameMida/agent-hud/internal/app"
	"github.com/FlameMida/agent-hud/internal/domain/config"
	"github.com/FlameMida/agent-hud/internal/port"
)

type stubPathUseCase struct {
	statusRep    port.PathConfigReport
	statusErr    error
	installRep   port.PathConfigReport
	installCode  int
	installErr   error
	uninstallRep port.PathConfigReport
	uninstallCd  int
	uninstallErr error
}

func (s *stubPathUseCase) Status(_ context.Context, _ map[string]string) (port.PathConfigReport, error) {
	return s.statusRep, s.statusErr
}
func (s *stubPathUseCase) Install(_ context.Context, _ map[string]string, _ port.PathInstallOptions) (port.PathConfigReport, int, error) {
	return s.installRep, s.installCode, s.installErr
}
func (s *stubPathUseCase) Uninstall(_ context.Context, _ map[string]string) (port.PathConfigReport, int, error) {
	return s.uninstallRep, s.uninstallCd, s.uninstallErr
}

type stubInitUseCase struct {
	detectRep port.InitDetectReport
	detectErr error
	applyRep  port.InitApplyReport
	applyCode int
	applyErr  error
}

func (s *stubInitUseCase) Detect(_ context.Context, _ port.InitDetectRequest) (port.InitDetectReport, error) {
	return s.detectRep, s.detectErr
}
func (s *stubInitUseCase) Apply(_ context.Context, _ port.InitApplyRequest) (port.InitApplyReport, int, error) {
	return s.applyRep, s.applyCode, s.applyErr
}

type stubWireUseCase struct {
	wireRes   port.WireResult
	wireErr   error
	unwireRes port.UnwireResult
	unwireErr error
}

func (s *stubWireUseCase) Wire(_ context.Context, _ string, _ bool) (port.WireResult, error) {
	return s.wireRes, s.wireErr
}
func (s *stubWireUseCase) WireWithOptions(_ context.Context, _ string, _ port.WireOptions) (port.WireResult, error) {
	return s.wireRes, s.wireErr
}
func (s *stubWireUseCase) Unwire(_ context.Context, _ string) (port.UnwireResult, error) {
	return s.unwireRes, s.unwireErr
}

type stubSyncUseCase struct {
	rep  port.SyncReport
	code int
	err  error
}

func (s *stubSyncUseCase) Sync(_ context.Context, _ port.SyncRequest) (port.SyncReport, int, error) {
	return s.rep, s.code, s.err
}

type stubUninstallUseCase struct {
	plan      port.UninstallPlan
	planErr   error
	applyRep  port.UninstallReport
	applyCode int
	applyErr  error
}

func (s *stubUninstallUseCase) Plan(_ context.Context, _ port.UninstallRequest) (port.UninstallPlan, error) {
	return s.plan, s.planErr
}
func (s *stubUninstallUseCase) Apply(_ context.Context, _ port.UninstallRequest) (port.UninstallReport, int, error) {
	return s.applyRep, s.applyCode, s.applyErr
}

type stubConfigAll struct {
	inspectRep port.ConfigInspectReport
	inspectErr error
	applyRes   port.ConfigPatchResult
	applyErr   error
	themesRep  port.ThemeCatalogReport
	undoErr    error
	resetErr   error
	getVal     string
	schemaRaw  []byte
	editable   port.EditableConfig
}

func (s *stubConfigAll) Get(_ string, _ string) (string, error)   { return s.getVal, nil }
func (s *stubConfigAll) Set(_ string, _ bool, _ []string) error   { return nil }
func (s *stubConfigAll) Unset(_ string, _ bool, _ []string) error { return nil }
func (s *stubConfigAll) Undo(_ string, _ bool) error              { return s.undoErr }
func (s *stubConfigAll) Reset(_ string, _ bool) error             { return s.resetErr }
func (s *stubConfigAll) Schema() []byte                           { return s.schemaRaw }
func (s *stubConfigAll) LoadEditable(_ string, _ bool) (port.EditableConfig, error) {
	return s.editable, nil
}
func (s *stubConfigAll) SaveDraft(_ string, _ bool, _, _ config.Profile, _ string, _ bool) (string, error) {
	return "", nil
}
func (s *stubConfigAll) Inspect(_ string, _ bool) (port.ConfigInspectReport, error) {
	return s.inspectRep, s.inspectErr
}
func (s *stubConfigAll) Apply(_ port.ConfigPatchRequest) (port.ConfigPatchResult, error) {
	return s.applyRes, s.applyErr
}
func (s *stubConfigAll) Themes() port.ThemeCatalogReport { return s.themesRep }
func (s *stubConfigAll) PreviewDraft(_ context.Context, _ port.ConfigPreviewRequest) (port.ConfigPreviewReport, error) {
	return port.ConfigPreviewReport{}, nil
}

func assertNoLegacyLogfmtOrRawKeys(t *testing.T, label, out, errOut string) {
	t.Helper()
	combined := out + "\n" + errOut
	for _, bad := range []string{"action=", "ok=true", "ok=false", "exists=true", "exists=false", "in_path=", "capsule=true", "capsule=false", "cli.out.", "cli.help."} {
		if strings.Contains(combined, bad) {
			t.Errorf("%s leaked legacy logfmt or raw key %q:\nstdout:\n%s\nstderr:\n%s", label, bad, out, errOut)
		}
	}
}

func TestLifecycleAndConfigHumanOutputsMatchPresenterContract(t *testing.T) {
	ctx := context.Background()
	tr, err := i18n.NewEmbedTranslator("")
	if err != nil {
		t.Fatal(err)
	}
	enEnv := map[string]string{"AGENT_HUD_LOCALE": "en"}

	// 1. path status / install / uninstall + failure redaction.
	t.Run("path_status_install_uninstall_and_failure_redaction", func(t *testing.T) {
		pStub := &stubPathUseCase{
			statusRep: port.PathConfigReport{
				OK:              true,
				Operation:       "status",
				Action:          "configured",
				StablePath:      "/home/u/.local/share/agent-hud/bin/agent-hud",
				SymlinkPath:     "/home/u/.local/bin/agent-hud",
				PathGuidance:    "export PATH=\"$HOME/.local/bin:$PATH\"",
				ManualFollowups: []string{"verify shell profile"},
			},
			installRep: port.PathConfigReport{
				OK:           true,
				Operation:    "install",
				Action:       "installed",
				SymlinkPath:  "/home/u/.local/bin/agent-hud",
				RCFiles:      []string{"/home/u/.zshrc"},
				PathGuidance: "source ~/.zshrc",
			},
			uninstallRep: port.PathConfigReport{
				OK:              false,
				Operation:       "uninstall",
				Action:          "failed",
				Reason:          "permission_denied",
				Error:           "remove failed: token=sk-secret999999",
				PreservedPaths:  []string{"/home/u/.local/bin/agent-hud"},
				ManualFollowups: []string{"remove manually"},
			},
			uninstallCd:  1,
			uninstallErr: errors.New("remove failed: token=sk-secret999999"),
		}
		r := NewRunner(Deps{Path: pStub, Translator: tr})

		// status
		var out, errBuf bytes.Buffer
		code := r.Run(ctx, []string{"path", "status"}, nil, &out, &errBuf, enEnv)
		if code != 0 || errBuf.Len() != 0 {
			t.Fatalf("path status: code=%d err=%q", code, errBuf.String())
		}
		assertNoLegacyLogfmtOrRawKeys(t, "path status", out.String(), errBuf.String())
		if !strings.Contains(out.String(), "PATH is configured") || !strings.Contains(out.String(), "export PATH=") || !strings.Contains(out.String(), "verify shell profile") {
			t.Fatalf("path status missing expected content:\n%s", out.String())
		}
		if strings.Contains(out.String(), "\x1b[") {
			t.Fatalf("non-TTY path status leaked ANSI:\n%q", out.String())
		}

		// install
		out.Reset()
		errBuf.Reset()
		code = r.Run(ctx, []string{"path", "install"}, nil, &out, &errBuf, enEnv)
		if code != 0 || errBuf.Len() != 0 {
			t.Fatalf("path install: code=%d err=%q", code, errBuf.String())
		}
		assertNoLegacyLogfmtOrRawKeys(t, "path install", out.String(), errBuf.String())
		if !strings.Contains(out.String(), "User PATH configured") || !strings.Contains(out.String(), "source ~/.zshrc") {
			t.Fatalf("path install missing expected content:\n%s", out.String())
		}

		// uninstall failure -> redacted stderr, exit 1 preserved
		out.Reset()
		errBuf.Reset()
		code = r.Run(ctx, []string{"path", "uninstall"}, nil, &out, &errBuf, enEnv)
		if code != 1 {
			t.Fatalf("path uninstall failure expected exit 1, got %d", code)
		}
		assertNoLegacyLogfmtOrRawKeys(t, "path uninstall fail", out.String(), errBuf.String())
		if errBuf.Len() == 0 || strings.Contains(errBuf.String(), "sk-secret999999") || strings.Contains(out.String(), "sk-secret999999") {
			t.Fatalf("path uninstall stderr must be non-empty and redact secrets:\nstdout=%q\nstderr=%q", out.String(), errBuf.String())
		}
	})

	// 1b. Shared real corrupt .agent-hud-path-managed.json fixture across path status / doctor / doctor --fix / update.
	t.Run("shared_corrupt_path_metadata_across_four_commands_posix_and_windows", func(t *testing.T) {
		// Windows read-only MetadataWarning vs repair skipped(not_applicable) (runs on all OS via WithPathGOOS("windows")).
		t.Run("windows_readonly_metadata_warning_and_repair_not_applicable", func(t *testing.T) {
			tmp := t.TempDir()
			localApp := filepath.Join(tmp, "LocalAppData")
			wEnv := map[string]string{
				"HOME":             tmp,
				"LOCALAPPDATA":     localApp,
				"XDG_CONFIG_HOME":  filepath.Join(tmp, "cfg"),
				"XDG_CACHE_HOME":   filepath.Join(tmp, "cache"),
				"XDG_DATA_HOME":    filepath.Join(tmp, "data"),
				"AGENT_HUD_LOCALE": "en",
			}
			binDir := filepath.Join(paths.DataDir(wEnv), "bin")
			if err := os.MkdirAll(binDir, 0o755); err != nil {
				t.Fatal(err)
			}
			stableBin := filepath.Join(binDir, "agent-hud.exe")
			if err := os.WriteFile(stableBin, []byte("fake-win-bin"), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(binDir, ".agent-hud-path-managed.json"), []byte("{corrupt"), 0o600); err != nil {
				t.Fatal(err)
			}
			wEnv["PATH"] = binDir
			memWin := paths.NewMemoryWinEnvPathStore(binDir, paths.WinRegExpandSZ)
			pmWin := paths.NewPathManager(paths.WithPathGOOS("windows"), paths.WithWinEnvPathStore(memWin))
			bmWin := paths.NewBinaryManager(paths.WithGOOS("windows"), paths.WithBinaryPathConfigurator(pmWin))
			cfgStore := jsonc.NewStore(paths.ConfigDir(wEnv))
			settingsStore := settings.NewJSONSettingsStore(settings.WithEnv(wEnv), settings.WithEmbeddedPiPackage(agenthud.PiPackageFS, "2.2.0"))
			docSvc := app.NewDoctorService("2.2.0", cfgStore, stubSmokeRender{}, settingsStore)
			docSvc.SetBinaryInspector(bmWin, wEnv)
			repSvc := app.NewRepairService("2.2.0", stableBin, cfgStore, settingsStore, docSvc, nil, nil)
			repSvc.SetPathConfigurator(pmWin, wEnv)
			pathSvc := app.NewPathService(pmWin)
			rWin := NewRunner(Deps{Path: pathSvc, Doctor: docSvc, Repair: repSvc, Translator: tr})

			// path status -> exit 0 + MetadataWarning
			var out, errBuf bytes.Buffer
			code := rWin.Run(ctx, []string{"path", "status"}, nil, &out, &errBuf, wEnv)
			if code != 0 {
				t.Fatalf("windows path status exit=%d, want 0 (err=%q)", code, errBuf.String())
			}
			if !strings.Contains(out.String(), "corrupt_metadata") {
				t.Fatalf("windows path status must surface MetadataWarning:\n%s", out.String())
			}

			// doctor -> exit 0 + MetadataWarning
			out.Reset()
			errBuf.Reset()
			code = rWin.Run(ctx, []string{"doctor"}, nil, &out, &errBuf, wEnv)
			if code != 0 {
				t.Fatalf("windows doctor exit=%d, want 0 (err=%q)", code, errBuf.String())
			}
			if !strings.Contains(out.String(), "corrupt_metadata") || strings.Contains(out.String(), "All checks passed") {
				t.Fatalf("windows doctor must surface MetadataWarning and not claim all passed:\n%s", out.String())
			}

			// doctor --fix --json -> path.symlink stays skipped (not_applicable)
			out.Reset()
			errBuf.Reset()
			code = rWin.Run(ctx, []string{"doctor", "--fix", "--json"}, nil, &out, &errBuf, wEnv)
			if code != 0 {
				t.Fatalf("windows doctor --fix exit=%d, want 0 (out=%s err=%s)", code, out.String(), errBuf.String())
			}
			var rRep port.RepairReport
			if err := json.Unmarshal(out.Bytes(), &rRep); err != nil {
				t.Fatalf("unmarshal repair json: %v", err)
			}
			foundPathNA := false
			for _, a := range rRep.Actions {
				if a.ID == "path.symlink" && a.Status == "skipped" && a.Message == "not_applicable" {
					foundPathNA = true
				}
			}
			if !foundPathNA {
				t.Fatalf("windows repair expected path.symlink skipped(not_applicable), got %+v", rRep.Actions)
			}
		})

		if runtime.GOOS != "windows" {
			t.Run("posix_four_commands_same_corrupt_metadata", func(t *testing.T) {
				tmp := t.TempDir()
				dataHome := filepath.Join(tmp, "data")
				cfgHome := filepath.Join(tmp, "cfg")
				cacheHome := filepath.Join(tmp, "cache")
				srcDir := filepath.Join(tmp, "src-bin")
				localBin := filepath.Join(tmp, ".local", "bin")
				for _, d := range []string{srcDir, localBin} {
					if err := os.MkdirAll(d, 0o755); err != nil {
						t.Fatal(err)
					}
				}
				binBytes := []byte("#!/bin/sh\necho ok\n")
				srcBin := filepath.Join(srcDir, "agent-hud")
				if err := os.WriteFile(srcBin, binBytes, 0o755); err != nil {
					t.Fatal(err)
				}
				sum := sha256.Sum256(binBytes)
				binSHA := hex.EncodeToString(sum[:])

				pEnv := map[string]string{
					"HOME":                       tmp,
					"XDG_DATA_HOME":              dataHome,
					"XDG_CONFIG_HOME":            cfgHome,
					"XDG_CACHE_HOME":             cacheHome,
					"CLAUDE_CONFIG_DIR":          filepath.Join(tmp, "claude"),
					"ANTIGRAVITY_CLI_CONFIG_DIR": filepath.Join(tmp, "agy"),
					"CODEX_HOME":                 filepath.Join(tmp, "codex"),
					"PI_CODING_AGENT_DIR":        filepath.Join(tmp, "pi"),
					"SHELL":                      "/bin/zsh",
					"PATH":                       localBin + ":/usr/bin:/bin",
					"AGENT_HUD_LOCALE":           "en",
				}
				pm := paths.NewPathManager()
				bm := paths.NewBinaryManager(
					paths.WithExecutablePathFn(func() (string, error) { return srcBin, nil }),
					paths.WithBinaryPathConfigurator(pm),
				)
				if _, err := bm.InstallToStable(ctx, "2.2.0", pEnv); err != nil {
					t.Fatalf("InstallToStable: %v", err)
				}
				stableBin := paths.StableBinaryPath(pEnv)
				if err := os.Symlink(stableBin, filepath.Join(localBin, "agent-hud")); err != nil {
					t.Fatal(err)
				}
				// Corrupt .agent-hud-path-managed.json while keeping valid symlink and PATH!
				metaPath := filepath.Join(filepath.Dir(stableBin), ".agent-hud-path-managed.json")
				if err := os.WriteFile(metaPath, []byte("{corrupt json"), 0o600); err != nil {
					t.Fatal(err)
				}

				cfgStore := jsonc.NewStore(paths.ConfigDir(pEnv))
				settingsStore := settings.NewJSONSettingsStore(settings.WithEnv(pEnv), settings.WithEmbeddedPiPackage(agenthud.PiPackageFS, "2.2.0"))
				docSvc := app.NewDoctorService("2.2.0", cfgStore, stubSmokeRender{}, settingsStore)
				docSvc.SetBinaryInspector(bm, pEnv)
				repSvc := app.NewRepairService("2.2.0", stableBin, cfgStore, settingsStore, docSvc, nil, nil)
				repSvc.SetPathConfigurator(pm, pEnv)
				pathSvc := app.NewPathService(pm)
				updState := updateadapter.NewStateStore(filepath.Join(cacheHome, "agent-hud"))
				updSvc := app.NewUpdateService("2.2.0", cfgStore, updateadapter.NewHTTPFetcher(), updateadapter.NewArchiveVerifier(), bm, updState, updateadapter.NewPostApplyRunner(), pm, settingsStore, nil, time.Now)

				r := NewRunner(Deps{
					Path:       pathSvc,
					Doctor:     docSvc,
					Repair:     repSvc,
					Update:     updSvc,
					Translator: tr,
				})

				// 1) path status -> exit 0, PATH configured AND MetadataWarning shown, --json has zero new keys
				var out, errBuf bytes.Buffer
				code := r.Run(ctx, []string{"path", "status"}, nil, &out, &errBuf, pEnv)
				if code != 0 {
					t.Fatalf("posix path status exit=%d, want 0 (err=%q)", code, errBuf.String())
				}
				assertNoLegacyLogfmtOrRawKeys(t, "posix path status", out.String(), errBuf.String())
				if !strings.Contains(out.String(), "PATH is configured") || !strings.Contains(out.String(), "corrupt_metadata") {
					t.Fatalf("posix path status must show both ready PATH and corrupt_metadata warning:\n%s", out.String())
				}
				out.Reset()
				errBuf.Reset()
				code = r.Run(ctx, []string{"path", "status", "--json"}, nil, &out, &errBuf, pEnv)
				if code != 0 {
					t.Fatalf("posix path status --json exit=%d", code)
				}
				var pathJSON map[string]any
				if err := json.Unmarshal(out.Bytes(), &pathJSON); err != nil {
					t.Fatalf("unmarshal path json: %v", err)
				}
				if _, leaked := pathJSON["metadataWarning"]; leaked {
					t.Fatalf("path status --json leaked MetadataWarning key: %v", pathJSON)
				}

				// 2) doctor -> exit 0, ready + corrupt_metadata warning
				out.Reset()
				errBuf.Reset()
				code = r.Run(ctx, []string{"doctor"}, nil, &out, &errBuf, pEnv)
				if code != 0 {
					t.Fatalf("posix doctor exit=%d, want 0 (err=%q)", code, errBuf.String())
				}
				if !strings.Contains(out.String(), "corrupt_metadata") || strings.Contains(out.String(), "All checks passed") {
					t.Fatalf("posix doctor must show corrupt_metadata warning:\n%s", out.String())
				}

				// 3) doctor --fix -> exit 1, path.symlink failed with corrupt_metadata
				out.Reset()
				errBuf.Reset()
				code = r.Run(ctx, []string{"doctor", "--fix"}, nil, &out, &errBuf, pEnv)
				if code != 1 {
					t.Fatalf("posix doctor --fix exit=%d, want 1 (out=%s err=%s)", code, out.String(), errBuf.String())
				}
				if !strings.Contains(out.String(), "corrupt_metadata:") {
					t.Fatalf("posix doctor --fix must show structured corrupt_metadata prefix:\n%s", out.String())
				}

				// 4) update --post-apply -> exit 0 post-commit warning + --json zero new keys
				out.Reset()
				errBuf.Reset()
				code = r.Run(ctx, []string{"update", "--post-apply", "--expected-version", "2.2.0", "--expected-sha256", binSHA}, nil, &out, &errBuf, pEnv)
				if code != 0 {
					t.Fatalf("posix update --post-apply exit=%d, want 0 (out=%s err=%s)", code, out.String(), errBuf.String())
				}
				if !strings.Contains(out.String(), "PATH symlink") {
					t.Fatalf("posix update --post-apply must surface PATH symlink failure:\n%s", out.String())
				}
				out.Reset()
				errBuf.Reset()
				code = r.Run(ctx, []string{"update", "--post-apply", "--expected-version", "2.2.0", "--expected-sha256", binSHA, "--json"}, nil, &out, &errBuf, pEnv)
				if code != 0 {
					t.Fatalf("posix update --post-apply --json exit=%d", code)
				}
				var updJSON map[string]any
				if err := json.Unmarshal(out.Bytes(), &updJSON); err != nil {
					t.Fatalf("unmarshal update json: %v", err)
				}
				if _, leaked := updJSON["postCommitWarnings"]; leaked {
					t.Fatalf("update --json leaked PostCommitWarnings key: %v", updJSON)
				}
			})
		}
	})

	// 2. init --detect (real JSONSettingsStore fixture) & init --apply.
	t.Run("init_detect_real_settings_folding_and_init_apply", func(t *testing.T) {
		tmp := t.TempDir()
		iEnv := map[string]string{
			"HOME":                       tmp,
			"XDG_CONFIG_HOME":            filepath.Join(tmp, "cfg"),
			"XDG_CACHE_HOME":             filepath.Join(tmp, "cache"),
			"XDG_DATA_HOME":              filepath.Join(tmp, "data"),
			"CLAUDE_CONFIG_DIR":          filepath.Join(tmp, "claude"),
			"ANTIGRAVITY_CLI_CONFIG_DIR": filepath.Join(tmp, "agy-cli"),
			"ANTIGRAVITY_SKILLS_DIR":     filepath.Join(tmp, "agy-skills"),
			"CODEX_HOME":                 filepath.Join(tmp, "codex"),
			"PI_CODING_AGENT_DIR":        filepath.Join(tmp, "pi"),
			"AGENT_HUD_LOCALE":           "en",
		}
		// Claude: foreign statusLine conflict.
		if err := os.MkdirAll(iEnv["CLAUDE_CONFIG_DIR"], 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(iEnv["CLAUDE_CONFIG_DIR"], "settings.json"), []byte(`{"statusLine":{"type":"command","command":"foreign-status"}}`), 0o600); err != nil {
			t.Fatal(err)
		}
		// Agy: standalone foreign SKILL.md AND corrupt wire-state/agy.json (absent settings.json).
		agySkillDir := filepath.Join(iEnv["ANTIGRAVITY_SKILLS_DIR"], "agent-hud")
		if err := os.MkdirAll(agySkillDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(agySkillDir, "SKILL.md"), []byte("# custom user skill\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		wsDir := filepath.Join(iEnv["XDG_DATA_HOME"], "agent-hud", "wire-state")
		if err := os.MkdirAll(wsDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(wsDir, "agy.json"), []byte("{corrupt wire state"), 0o600); err != nil {
			t.Fatal(err)
		}
		// Pi & Codex: cleanly absent (Pi has SkillStatus="bundled_pi").

		store := settings.NewJSONSettingsStore(settings.WithEnv(iEnv), settings.WithEmbeddedPiPackage(agenthud.PiPackageFS, "2.2.0"))
		cfgStore := jsonc.NewStore(paths.ConfigDir(iEnv))
		bm := paths.NewBinaryManager()
		initSvc := app.NewInitService("2.2.0", bm, cfgStore, nil, store, nil)
		r := NewRunner(Deps{Init: initSvc, Translator: tr})

		var out, errBuf bytes.Buffer
		code := r.Run(ctx, []string{"init", "--detect"}, nil, &out, &errBuf, iEnv)
		if code != 0 || errBuf.Len() != 0 {
			t.Fatalf("init --detect exit=%d err=%q", code, errBuf.String())
		}
		assertNoLegacyLogfmtOrRawKeys(t, "init --detect real", out.String(), errBuf.String())
		s := out.String()
		// Claude foreign conflict with --replace-hosts hint must be shown.
		if !strings.Contains(s, "Claude Code") || !strings.Contains(s, "--replace-hosts claude") {
			t.Fatalf("init --detect must show Claude foreign owner + --replace-hosts hint:\n%s", s)
		}
		// Agy has foreign_preserved skill + corrupt wire-state -> MUST NOT fold!
		if !strings.Contains(s, "Agy CLI") || !strings.Contains(s, "corrupt_wire_state:") {
			t.Fatalf("init --detect must never fold Agy with standalone foreign skill / corrupt wire-state:\n%s", s)
		}
		// Pi (bundled_pi) and Codex (clean absent) must be folded in Not detected line.
		if !strings.Contains(s, "Not detected:") || !strings.Contains(s, "Pi") || !strings.Contains(s, "Codex CLI") || !strings.Contains(s, "--verbose") {
			t.Fatalf("init --detect should fold clean absent Pi and Codex:\n%s", s)
		}

		// Synthetic Inspect error on undetected host must NEVER fold.
		initStub := &stubInitUseCase{
			detectRep: port.InitDetectReport{
				OK: true,
				Binary: port.BinaryStatus{
					StablePath:   "/home/u/.local/share/agent-hud/bin/agent-hud",
					StableExists: true,
					InPath:       true,
				},
				Config: port.InitConfigStatus{GlobalExists: true, GlobalValid: true},
				Hosts: []port.InitHostCheck{
					{HostCheck: port.HostCheck{Host: "claude", Detected: false, Ownership: "none", StatusMessage: "inspect failed: sk-secret111111"}},
					{HostCheck: port.HostCheck{Host: "pi", Detected: false, Ownership: "none", SkillStatus: "bundled_pi", StatusMessage: "not detected"}},
				},
			},
			applyRep: port.InitApplyReport{
				OK:           true,
				ConfigAction: "unchanged",
				Binary: port.BinaryInstallResult{
					Action: "up_to_date",
					BinaryStatus: port.BinaryStatus{
						StablePath:   "/home/u/.local/share/agent-hud/bin/agent-hud",
						PathGuidance: "export PATH=\"$HOME/.local/bin:$PATH\"",
					},
					PathResult: &port.PathConfigReport{
						OK:     false,
						Action: "failed",
						Reason: "permission_denied",
						Error:  "cannot write ~/.zshrc: sk-secret222222",
					},
				},
				Hosts: []port.InitHostResult{
					{Host: "claude", Status: "wired", SettingsPath: "/home/u/.claude/settings.json", SkillStatus: "error", SkillError: "skill write denied token=sk-secret333333"},
					{Host: "codex", Status: "skipped_foreign", Message: "foreign statusLine"},
				},
			},
			applyCode: 0,
		}
		rStub := NewRunner(Deps{Init: initStub, Translator: tr})

		out.Reset()
		errBuf.Reset()
		code = rStub.Run(ctx, []string{"init", "--detect"}, nil, &out, &errBuf, enEnv)
		if code != 0 {
			t.Fatalf("stub init --detect exit=%d", code)
		}
		if !strings.Contains(out.String(), "Claude Code") || strings.Contains(out.String(), "sk-secret111111") {
			t.Fatalf("init --detect inspect error must remain expanded and redacted:\n%s", out.String())
		}

		// init --apply: PathResult.OK=false warning + foreign conflict + PathGuidance + SkillStatus="error" redacted on stderr.
		out.Reset()
		errBuf.Reset()
		code = rStub.Run(ctx, []string{"init", "--apply", "--hosts", "claude"}, nil, &out, &errBuf, enEnv)
		if code != 0 {
			t.Fatalf("init --apply exit=%d, want 0", code)
		}
		assertNoLegacyLogfmtOrRawKeys(t, "init --apply", out.String(), errBuf.String())
		if !strings.Contains(out.String(), "PATH setup issue") || strings.Contains(out.String(), "sk-secret222222") {
			t.Fatalf("init --apply must surface redacted PathResult.OK=false warning:\n%s", out.String())
		}
		if !strings.Contains(out.String(), "Codex CLI") || !strings.Contains(out.String(), "export PATH=") {
			t.Fatalf("init --apply must surface foreign conflict and PathGuidance:\n%s", out.String())
		}
		if errBuf.Len() == 0 || !strings.Contains(errBuf.String(), "Claude Code") || strings.Contains(errBuf.String(), "sk-secret333333") {
			t.Fatalf("init --apply SkillStatus=error must write redacted warning to stderr:\n%q", errBuf.String())
		}
	})

	// 3. wire (Claude path, Pi RedactPathSensitive preserving trailing space, skill error stderr) & unwire (3 host classes, zero RestoredCommand leak).
	t.Run("wire_and_unwire_three_host_classes_and_redaction", func(t *testing.T) {
		// wire Claude with SkillStatus="error"
		wStub := &stubWireUseCase{
			wireRes: port.WireResult{
				Host:         "claude",
				SettingsPath: "/home/u/.claude/settings.json",
				Command:      "/home/u/.local/share/agent-hud/bin/agent-hud render --host claude",
				SkillStatus:  "error",
				SkillError:   "disk full token=sk-secret444444",
			},
		}
		r := NewRunner(Deps{Wire: wStub, Translator: tr})
		var out, errBuf bytes.Buffer
		code := r.Run(ctx, []string{"wire", "--host", "claude"}, nil, &out, &errBuf, enEnv)
		if code != 0 {
			t.Fatalf("wire claude exit=%d", code)
		}
		assertNoLegacyLogfmtOrRawKeys(t, "wire claude", out.String(), errBuf.String())
		if !strings.Contains(out.String(), "Wired Claude Code") || !strings.Contains(out.String(), "/home/u/.claude/settings.json") {
			t.Fatalf("wire claude output mismatch:\n%s", out.String())
		}
		if errBuf.Len() == 0 || strings.Contains(errBuf.String(), "sk-secret444444") {
			t.Fatalf("wire claude skill warning must be redacted on stderr: %q", errBuf.String())
		}

		// wire Pi preserves non-sensitive trailing space in res.Command while redacting secrets
		piCmd := "/tmp/my pi pkg   "
		wStub.wireRes = port.WireResult{
			Host:         "pi",
			SettingsPath: "/home/u/.pi/agent/settings.json",
			Command:      piCmd,
		}
		out.Reset()
		errBuf.Reset()
		code = r.Run(ctx, []string{"wire", "--host", "pi"}, nil, &out, &errBuf, enEnv)
		if code != 0 || errBuf.Len() != 0 {
			t.Fatalf("wire pi exit=%d err=%q", code, errBuf.String())
		}
		if !strings.Contains(out.String(), piCmd) || !strings.Contains(out.String(), "/home/u/.pi/agent/settings.json") {
			t.Fatalf("wire pi must display SettingsPath and RedactPathSensitive(Command) preserving trailing spaces:\n%q", out.String())
		}

		// unwire 3 host classes with sensitive RestoredCommand -> NEVER output RestoredCommand!
		secretRestored := "foreign-bin --api-key sk-secret555555"
		cases := []struct {
			host       string
			wantSubstr string
			forbidSub  string
		}{
			{"claude", "statusLine", ""},
			{"agy", "statusLine", ""},
			{"pi", "Pi extension package", "statusLine"},
			{"codex", "Codex configuration", "statusLine"},
		}
		for _, tc := range cases {
			wStub.unwireRes = port.UnwireResult{
				Host:            tc.host,
				SettingsPath:    "/home/u/." + tc.host + "/settings",
				RestoredBackup:  true,
				RestoredCommand: secretRestored,
			}
			out.Reset()
			errBuf.Reset()
			code = r.Run(ctx, []string{"unwire", "--host", tc.host}, nil, &out, &errBuf, enEnv)
			if code != 0 || errBuf.Len() != 0 {
				t.Fatalf("unwire %s exit=%d err=%q", tc.host, code, errBuf.String())
			}
			if !strings.Contains(out.String(), tc.wantSubstr) {
				t.Errorf("unwire %s expected %q, got:\n%s", tc.host, tc.wantSubstr, out.String())
			}
			if tc.forbidSub != "" && strings.Contains(out.String(), tc.forbidSub) {
				t.Errorf("unwire %s must NOT contain %q, got:\n%s", tc.host, tc.forbidSub, out.String())
			}
			if strings.Contains(out.String(), "foreign-bin") || strings.Contains(out.String(), "sk-secret555555") {
				t.Errorf("unwire %s leaked RestoredCommand:\n%s", tc.host, out.String())
			}
		}

		// Real Codex MCP-only restore fixture (no prior status_line_provider, only prior mcp_servers.agent-hud).
		t.Run("real_codex_mcp_only_restore_omits_statusline_copy", func(t *testing.T) {
			tmp := t.TempDir()
			codexHome := filepath.Join(tmp, "codex")
			if err := os.MkdirAll(codexHome, 0o755); err != nil {
				t.Fatal(err)
			}
			cEnv := map[string]string{
				"HOME":             tmp,
				"XDG_DATA_HOME":    filepath.Join(tmp, "data"),
				"XDG_CONFIG_HOME":  filepath.Join(tmp, "cfg"),
				"XDG_CACHE_HOME":   filepath.Join(tmp, "cache"),
				"CODEX_HOME":       codexHome,
				"AGENT_HUD_LOCALE": "en",
			}
			origToml := "[mcp_servers.agent-hud]\ncommand = \"custom-mcp-secret-sk-abc123456\"\n"
			if err := os.WriteFile(filepath.Join(codexHome, "config.toml"), []byte(origToml), 0o600); err != nil {
				t.Fatal(err)
			}
			store := settings.NewJSONSettingsStore(settings.WithEnv(cEnv), settings.WithEmbeddedPiPackage(agenthud.PiPackageFS, "2.2.0"))
			wireSvc := app.NewWireService(store, "/usr/local/bin/agent-hud")
			rReal := NewRunner(Deps{Wire: wireSvc, Translator: tr})

			var wOut, wErr bytes.Buffer
			if c := rReal.Run(ctx, []string{"wire", "--host", "codex", "--replace", "--no-skill"}, nil, &wOut, &wErr, cEnv); c != 0 {
				t.Fatalf("wire codex mcp-only exit=%d out=%s err=%s", c, wOut.String(), wErr.String())
			}
			wOut.Reset()
			wErr.Reset()
			if c := rReal.Run(ctx, []string{"unwire", "--host", "codex"}, nil, &wOut, &wErr, cEnv); c != 0 {
				t.Fatalf("unwire codex mcp-only exit=%d out=%s err=%s", c, wOut.String(), wErr.String())
			}
			if !strings.Contains(wOut.String(), "Codex configuration") || strings.Contains(wOut.String(), "statusLine") || strings.Contains(wOut.String(), "custom-mcp-secret") {
				t.Fatalf("real codex mcp-only unwire output mismatch:\n%s", wOut.String())
			}
		})
	})

	// 4. sync (--target all, --target pricing, --target quota missing Agy, --offline).
	t.Run("sync_targets_and_offline", func(t *testing.T) {
		sStub := &stubSyncUseCase{
			rep: port.SyncReport{
				OK:      true,
				Offline: false,
				Pricing: port.SyncPricingReport{Status: "updated", Models: 148},
				Quota:   port.SyncQuotaReport{Status: "skipped", Host: "agy", Reason: "agy_not_installed"},
			},
			code: 0,
		}
		r := NewRunner(Deps{Sync: sStub, Translator: tr})

		// --target all
		var out, errBuf bytes.Buffer
		code := r.Run(ctx, []string{"sync"}, nil, &out, &errBuf, enEnv)
		if code != 0 || errBuf.Len() != 0 {
			t.Fatalf("sync all exit=%d err=%q", code, errBuf.String())
		}
		assertNoLegacyLogfmtOrRawKeys(t, "sync all", out.String(), errBuf.String())
		if !strings.Contains(out.String(), "148 models") || strings.Contains(out.String(), "models=148") || !strings.Contains(out.String(), "Agy quota cache") {
			t.Fatalf("sync all output mismatch:\n%s", out.String())
		}

		// --target pricing (only pricing shown)
		out.Reset()
		errBuf.Reset()
		code = r.Run(ctx, []string{"sync", "--target", "pricing"}, nil, &out, &errBuf, enEnv)
		if code != 0 {
			t.Fatalf("sync pricing exit=%d", code)
		}
		if !strings.Contains(out.String(), "Pricing catalog") || strings.Contains(out.String(), "Agy quota cache") {
			t.Fatalf("sync --target pricing should only show pricing target:\n%s", out.String())
		}

		// --target quota with missing Agy -> exit 1 + explicit status
		sStub.rep = port.SyncReport{
			OK:      false,
			Offline: false,
			Pricing: port.SyncPricingReport{Status: "skipped", Reason: "not_requested"},
			Quota:   port.SyncQuotaReport{Status: "skipped", Host: "agy", Reason: "agy_not_installed"},
		}
		sStub.code = 1
		out.Reset()
		errBuf.Reset()
		code = r.Run(ctx, []string{"sync", "--target", "quota"}, nil, &out, &errBuf, enEnv)
		if code != 1 {
			t.Fatalf("sync quota missing Agy expected exit 1, got %d", code)
		}
		if !strings.Contains(out.String()+errBuf.String(), "Agy quota cache") || !strings.Contains(out.String()+errBuf.String(), "Sync failed") {
			t.Fatalf("sync --target quota missing Agy should show explicit failure:\nstdout=%s\nstderr=%s", out.String(), errBuf.String())
		}

		// --offline
		sStub.rep = port.SyncReport{
			OK:      true,
			Offline: true,
			Pricing: port.SyncPricingReport{Status: "skipped", Reason: "offline"},
			Quota:   port.SyncQuotaReport{Status: "skipped", Host: "agy", Reason: "offline"},
		}
		sStub.code = 0
		out.Reset()
		errBuf.Reset()
		code = r.Run(ctx, []string{"sync", "--offline"}, nil, &out, &errBuf, enEnv)
		if code != 0 {
			t.Fatalf("sync --offline exit=%d", code)
		}
		if !strings.Contains(out.String(), "Sync skipped (offline mode enabled)") {
			t.Fatalf("sync --offline mismatch:\n%s", out.String())
		}
	})

	// 5. uninstall --plan (dynamic all 5 purge targets via real UninstallService + BlockingReasons/ConfirmPurge/Followups)
	//    and uninstall --apply (real empty env + synthetic benign fold & non-foldable cases).
	t.Run("uninstall_plan_all_five_targets_and_apply_strict_folding", func(t *testing.T) {
		// 5a. Real UninstallService.Plan(--purge all) must dynamically render all 5 destructive targets.
		tmp := t.TempDir()
		uEnv := map[string]string{
			"HOME":                       tmp,
			"XDG_CONFIG_HOME":            filepath.Join(tmp, "cfg"),
			"XDG_CACHE_HOME":             filepath.Join(tmp, "cache"),
			"XDG_DATA_HOME":              filepath.Join(tmp, "data"),
			"CLAUDE_CONFIG_DIR":          filepath.Join(tmp, "claude"),
			"ANTIGRAVITY_CLI_CONFIG_DIR": filepath.Join(tmp, "agy-cli"),
			"ANTIGRAVITY_HOOKS_PATH":     filepath.Join(tmp, "agy-cfg", "hooks.json"),
			"ANTIGRAVITY_SKILLS_DIR":     filepath.Join(tmp, "agy-cfg", "skills"),
			"CODEX_HOME":                 filepath.Join(tmp, "codex"),
			"PI_CODING_AGENT_DIR":        filepath.Join(tmp, "pi"),
			"AGENT_HUD_SOCKET":           filepath.Join(tmp, "cache", "agent-hud", "daemon.sock"),
			"AGENT_HUD_LOCALE":           "en",
		}
		memWin := paths.NewMemoryWinEnvPathStore("", paths.WinRegExpandSZ)
		rReal := NewDefaultRunnerWithOptions(uEnv, WithPathOptions(paths.WithWinEnvPathStore(memWin)))

		var out, errBuf bytes.Buffer
		code := rReal.Run(ctx, []string{"uninstall", "--plan", "--purge", "all"}, nil, &out, &errBuf, uEnv)
		if code != 0 || errBuf.Len() != 0 {
			t.Fatalf("real uninstall --plan --purge all exit=%d err=%q", code, errBuf.String())
		}
		assertNoLegacyLogfmtOrRawKeys(t, "real uninstall --plan", out.String(), errBuf.String())
		planOut := out.String()
		for _, wantTarget := range []string{
			"Cache directory (irreversible)",
			"Managed Pi extension package (irreversible)",
			"Config directory (irreversible)",
			"Owned data residuals (irreversible)",
			"Managed stable binary (irreversible)",
			"--confirm-purge",
		} {
			if !strings.Contains(planOut, wantTarget) {
				t.Errorf("real uninstall --plan --purge all missing target %q:\n%s", wantTarget, planOut)
			}
		}

		// 5b. Real UninstallService.Apply in empty isolated env with --purge all --confirm-purge:
		//     host.* / daemon.shutdown / purge.binary fold cleanly; purge.cache / purge.config with retained flock PreservedPaths stay expanded!
		out.Reset()
		errBuf.Reset()
		code = rReal.Run(ctx, []string{"uninstall", "--apply", "--purge", "all", "--confirm-purge"}, nil, &out, &errBuf, uEnv)
		if code != 0 || errBuf.Len() != 0 {
			t.Fatalf("real uninstall --apply empty env exit=%d out=%s err=%q", code, out.String(), errBuf.String())
		}
		assertNoLegacyLogfmtOrRawKeys(t, "real uninstall --apply", out.String(), errBuf.String())
		applyRealOut := out.String()
		if !strings.Contains(applyRealOut, "benign steps skipped") || !strings.Contains(applyRealOut, "--verbose") {
			t.Fatalf("real uninstall --apply should fold clean host/daemon/binary steps:\n%s", applyRealOut)
		}
		// Retained lifecycle-*.flock in PreservedPaths must force purge.cache / purge.config expanded!
		if !strings.Contains(applyRealOut, "lifecycle-cache.flock") || !strings.Contains(applyRealOut, "lifecycle-config.flock") {
			t.Fatalf("real uninstall --apply must expand purge.cache and purge.config with retained flock PreservedPaths:\n%s", applyRealOut)
		}

		// 5c. Synthetic UninstallPlan with BlockingReasons, HasUnfinishedJournal, RequiresConfirmPurge, ManualFollowups.
		uStub := &stubUninstallUseCase{
			plan: port.UninstallPlan{
				OK:                   false,
				HasUnfinishedJournal: true,
				RequiresConfirmPurge: true,
				BlockingReasons:      []string{"active claude host depends on stable binary"},
				ManualFollowups:      []string{"check custom PATH snippet"},
				Steps: []port.UninstallStepPlan{
					{ID: "host.claude", Phase: "phase_a", Target: "claude", Action: "unwire"},
					{ID: "purge.binary", Phase: "phase_b", Target: "binary", Action: "purge"},
				},
			},
		}
		rStub := NewRunner(Deps{Uninstall: uStub, Translator: tr})
		out.Reset()
		errBuf.Reset()
		code = rStub.Run(ctx, []string{"uninstall", "--plan"}, nil, &out, &errBuf, enEnv)
		if code != 0 {
			t.Fatalf("stub uninstall --plan exit=%d", code)
		}
		for _, want := range []string{"Unfinished uninstall journal", "active claude host depends on stable binary", "--confirm-purge", "check custom PATH snippet"} {
			if !strings.Contains(out.String(), want) {
				t.Errorf("stub uninstall --plan missing %q:\n%s", want, out.String())
			}
		}

		// 5d. Synthetic UninstallReport: benign directory-not-exist folding + --verbose + non-foldable cases.
		uStub.applyRep = port.UninstallReport{
			OK:                   true,
			RunID:                "run-1234",
			ManualActionRequired: true,
			ManualFollowups:      []string{"manually delete unmanaged /usr/local/bin/agent-hud"},
			Steps: []port.UninstallStepResult{
				// Benign skipped (all should fold in default mode)
				{ID: "host.claude", Phase: "phase_a", Target: "claude", Status: "skipped", Message: "not_wired"},
				{ID: "daemon.shutdown", Phase: "phase_a", Target: "daemon", Status: "skipped", Message: "not_running"},
				{ID: "purge.cache", Phase: "phase_b", Target: "cache", Status: "skipped", Message: "cache directory does not exist"},
				{ID: "purge.config", Phase: "phase_b", Target: "config", Status: "skipped", Message: "config directory does not exist"},
				{ID: "purge.pi_package", Phase: "phase_b", Target: "pi_package", Status: "skipped", Message: "data directory does not exist"},
				{ID: "purge.data_residuals", Phase: "phase_b", Target: "data_residuals", Status: "skipped", Message: "data directory does not exist"},
				{ID: "purge.binary", Phase: "phase_b", Target: "binary", Status: "skipped", Message: "stable binary does not exist"},
				// Non-foldable cases
				{ID: "purge.binary", Phase: "phase_b", Target: "binary", Status: "skipped", Message: "stable binary is protected"},
				{ID: "host.agy", Phase: "phase_a", Target: "agy", Status: "skipped", Message: "unexpected_unknown_reason"},
				{ID: "host.codex", Phase: "phase_a", Target: "codex", Status: "partial_foreign_preserved", Message: "foreign provider kept", PreservedPaths: []string{"/home/u/.codex/config.toml"}},
				{ID: "purge.cache", Phase: "phase_b", Target: "cache", Status: "manual_required", Message: "manual cleanup needed"},
				{ID: "purge.config", Phase: "phase_b", Target: "config", Status: "blocked_by_prior_failure", Message: "blocked by earlier failure"},
			},
		}
		uStub.applyCode = 0
		out.Reset()
		errBuf.Reset()
		code = rStub.Run(ctx, []string{"uninstall", "--apply"}, nil, &out, &errBuf, enEnv)
		if code != 0 {
			t.Fatalf("stub uninstall --apply exit=%d", code)
		}
		s := out.String()
		assertNoLegacyLogfmtOrRawKeys(t, "stub uninstall --apply", s, errBuf.String())
		// 7 benign steps folded
		if !strings.Contains(s, "7 other benign steps skipped") {
			t.Fatalf("expected 7 benign steps folded:\n%s", s)
		}
		for _, mustShow := range []string{
			"manual follow-up required",
			"stable binary is protected",
			"unexpected_unknown_reason",
			"partial_foreign_preserved",
			"/home/u/.codex/config.toml",
			"manual cleanup needed",
			"blocked by earlier failure",
			"manually delete unmanaged /usr/local/bin/agent-hud",
		} {
			if !strings.Contains(s, mustShow) {
				t.Errorf("uninstall --apply must never fold %q:\n%s", mustShow, s)
			}
		}

		// --verbose expands all benign steps (no folded summary line)
		out.Reset()
		errBuf.Reset()
		code = rStub.Run(ctx, []string{"--verbose", "uninstall", "--apply"}, nil, &out, &errBuf, enEnv)
		if code != 0 {
			t.Fatalf("stub uninstall --apply --verbose exit=%d", code)
		}
		if strings.Contains(out.String(), "other benign steps skipped") || !strings.Contains(out.String(), "cache directory does not exist") {
			t.Fatalf("uninstall --apply --verbose must expand all skipped steps:\n%s", out.String())
		}
	})

	// 6. config inspect / apply (--dry-run, Changed=false, Changed=true) / themes / undo / reset + config get & schema unchanged.
	t.Run("config_lifecycle_presenter_and_raw_get_schema", func(t *testing.T) {
		cStub := &stubConfigAll{
			inspectRep: port.ConfigInspectReport{
				OK:        true,
				Scope:     "global",
				Path:      "/home/u/.config/agent-hud/config.jsonc",
				Exists:    true,
				Valid:     true,
				HasUndo:   true,
				RawSHA256: "8a4f2c9e11223344556677889900aabbccddeeff31b0",
			},
			themesRep: port.ThemeCatalogReport{
				OK: true,
				Themes: []port.ThemeCatalogItem{
					{Name: "tokyo-night", Capsule: false, Colors: config.ColorPalette{Model: "#7aa2f7"}},
					{Name: "capsule", Capsule: true, Colors: config.ColorPalette{Model: "#9ab8ff"}},
				},
			},
			getVal:    "compact",
			schemaRaw: []byte(`{"title":"agent-hud Configuration"}`),
			editable:  port.EditableConfig{Path: "/home/u/.config/agent-hud/config.jsonc"},
		}
		r := NewRunner(Deps{Config: cStub, Translator: tr})

		// config inspect
		var out, errBuf bytes.Buffer
		code := r.Run(ctx, []string{"config", "inspect"}, nil, &out, &errBuf, enEnv)
		if code != 0 || errBuf.Len() != 0 {
			t.Fatalf("config inspect exit=%d err=%q", code, errBuf.String())
		}
		assertNoLegacyLogfmtOrRawKeys(t, "config inspect", out.String(), errBuf.String())
		if !strings.Contains(out.String(), "Global Config") || !strings.Contains(out.String(), "valid") || !strings.Contains(out.String(), "8a4f2c9e…31b0") {
			t.Fatalf("config inspect mismatch:\n%s", out.String())
		}

		// config apply --dry-run
		cStub.applyRes = port.ConfigPatchResult{
			OK:          true,
			DryRun:      true,
			Changed:     true,
			Scope:       "global",
			Path:        "/home/u/.config/agent-hud/config.jsonc",
			ChangedKeys: []string{"theme.name"},
		}
		out.Reset()
		errBuf.Reset()
		code = r.Run(ctx, []string{"config", "apply", "--set", "theme.name=tokyo-night", "--dry-run"}, nil, &out, &errBuf, enEnv)
		if code != 0 {
			t.Fatalf("config apply --dry-run exit=%d", code)
		}
		assertNoLegacyLogfmtOrRawKeys(t, "config apply dry-run", out.String(), errBuf.String())
		if !strings.Contains(out.String(), "Dry-run preview (not written)") {
			t.Fatalf("config apply --dry-run must clearly state not written:\n%s", out.String())
		}

		// config apply Changed=false
		cStub.applyRes = port.ConfigPatchResult{
			OK:      true,
			DryRun:  false,
			Changed: false,
			Scope:   "global",
			Path:    "/home/u/.config/agent-hud/config.jsonc",
		}
		out.Reset()
		errBuf.Reset()
		code = r.Run(ctx, []string{"config", "apply", "--set", "theme.name=tokyo-night"}, nil, &out, &errBuf, enEnv)
		if code != 0 {
			t.Fatalf("config apply unchanged exit=%d", code)
		}
		if !strings.Contains(out.String(), "No changes") {
			t.Fatalf("config apply Changed=false must indicate no changes:\n%s", out.String())
		}

		// config apply Changed=true
		cStub.applyRes = port.ConfigPatchResult{
			OK:          true,
			DryRun:      false,
			Changed:     true,
			Scope:       "global",
			Path:        "/home/u/.config/agent-hud/config.jsonc",
			ChangedKeys: []string{"theme.name"},
			NewSHA256:   "abcdef1234567890",
		}
		out.Reset()
		errBuf.Reset()
		code = r.Run(ctx, []string{"config", "apply", "--set", "theme.name=tokyo-night"}, nil, &out, &errBuf, enEnv)
		if code != 0 {
			t.Fatalf("config apply changed exit=%d", code)
		}
		assertNoLegacyLogfmtOrRawKeys(t, "config apply changed", out.String(), errBuf.String())
		if !strings.Contains(out.String(), "Updated Global Config") || strings.Contains(out.String(), "changed=true") {
			t.Fatalf("config apply Changed=true mismatch:\n%s", out.String())
		}

		// config themes
		out.Reset()
		errBuf.Reset()
		code = r.Run(ctx, []string{"config", "themes"}, nil, &out, &errBuf, enEnv)
		if code != 0 {
			t.Fatalf("config themes exit=%d", code)
		}
		assertNoLegacyLogfmtOrRawKeys(t, "config themes", out.String(), errBuf.String())
		if !strings.Contains(out.String(), "#7aa2f7") || !strings.Contains(out.String(), "#9ab8ff") || !strings.Contains(out.String(), "capsule badge") {
			t.Fatalf("config themes mismatch:\n%s", out.String())
		}

		// config undo & reset
		out.Reset()
		errBuf.Reset()
		code = r.Run(ctx, []string{"config", "undo"}, nil, &out, &errBuf, enEnv)
		if code != 0 || !strings.Contains(out.String(), "Restored Global Config from undo backup") {
			t.Fatalf("config undo exit=%d out=%q", code, out.String())
		}
		out.Reset()
		errBuf.Reset()
		code = r.Run(ctx, []string{"config", "reset"}, nil, &out, &errBuf, enEnv)
		if code != 0 || !strings.Contains(out.String(), "Reset Global Config to defaults") {
			t.Fatalf("config reset exit=%d out=%q", code, out.String())
		}

		// config get & config schema remain untouched raw machine outputs
		out.Reset()
		errBuf.Reset()
		code = r.Run(ctx, []string{"config", "get", "preset"}, nil, &out, &errBuf, enEnv)
		if code != 0 || strings.TrimSpace(out.String()) != "compact" {
			t.Fatalf("config get raw output changed: exit=%d out=%q", code, out.String())
		}
		out.Reset()
		errBuf.Reset()
		code = r.Run(ctx, []string{"config", "schema"}, nil, &out, &errBuf, enEnv)
		if code != 0 || strings.TrimSpace(out.String()) != `{"title":"agent-hud Configuration"}` {
			t.Fatalf("config schema raw output changed: exit=%d out=%q", code, out.String())
		}
	})

	// 7. 5-locale sweep + NO_COLOR=1 / TTY dual-stream color gating across lifecycle & config commands.
	t.Run("five_locales_and_no_color_gating", func(t *testing.T) {
		r := NewRunner(Deps{
			Path: &stubPathUseCase{statusRep: port.PathConfigReport{OK: true, Operation: "status", Action: "configured", StablePath: "/bin/agent-hud"}},
			Init: &stubInitUseCase{detectRep: port.InitDetectReport{OK: true, Binary: port.BinaryStatus{InPath: true}, Config: port.InitConfigStatus{GlobalExists: true, GlobalValid: true}}},
			Wire: &stubWireUseCase{
				wireRes:   port.WireResult{Host: "claude", SettingsPath: "/tmp/s.json"},
				unwireRes: port.UnwireResult{Host: "codex", SettingsPath: "/tmp/c.toml", RestoredBackup: true},
			},
			Sync: &stubSyncUseCase{rep: port.SyncReport{OK: true, Offline: true}},
			Uninstall: &stubUninstallUseCase{
				plan:     port.UninstallPlan{OK: true, RequiresConfirmPurge: true, Steps: []port.UninstallStepPlan{{ID: "purge.cache", Phase: "phase_b", Target: "cache"}}},
				applyRep: port.UninstallReport{OK: true, RunID: "r1"},
			},
			Config: &stubConfigAll{
				inspectRep: port.ConfigInspectReport{OK: true, Scope: "global", Path: "/tmp/c.jsonc", Exists: true, Valid: true, RawSHA256: "1234567890abcdef"},
				themesRep:  port.ThemeCatalogReport{OK: true, Themes: []port.ThemeCatalogItem{{Name: "default", Colors: config.ColorPalette{Model: "#7aa2f7"}}}},
			},
			Translator: tr,
		})

		cmds := [][]string{
			{"path", "status"},
			{"init", "--detect"},
			{"wire", "--host", "claude"},
			{"unwire", "--host", "codex"},
			{"sync", "--offline"},
			{"uninstall", "--plan"},
			{"uninstall", "--apply"},
			{"config", "inspect"},
			{"config", "themes"},
			{"config", "undo"},
			{"config", "reset"},
		}

		for _, loc := range []string{"en", "zh-CN", "zh-TW", "ja", "ko"} {
			for _, args := range cmds {
				// TTY with NO_COLOR=1 -> zero ANSI
				ttyOut := &fakeTTYBuffer{tty: true}
				ttyErr := &fakeTTYBuffer{tty: true}
				code := r.Run(ctx, args, nil, ttyOut, ttyErr, map[string]string{"AGENT_HUD_LOCALE": loc, "NO_COLOR": "1"})
				if code != 0 {
					t.Fatalf("loc=%s cmd=%v exit=%d err=%q", loc, args, code, ttyErr.String())
				}
				assertNoLegacyLogfmtOrRawKeys(t, loc+" "+strings.Join(args, " "), ttyOut.String(), ttyErr.String())
				if strings.Contains(ttyOut.String(), "\x1b[") || strings.Contains(ttyErr.String(), "\x1b[") {
					t.Fatalf("loc=%s cmd=%v NO_COLOR=1 leaked ANSI", loc, args)
				}
			}
		}

		// TTY without NO_COLOR emits ANSI styling
		ttyOut := &fakeTTYBuffer{tty: true}
		ttyErr := &fakeTTYBuffer{tty: true}
		if code := r.Run(ctx, []string{"path", "status"}, nil, ttyOut, ttyErr, map[string]string{"AGENT_HUD_LOCALE": "zh-CN"}); code != 0 {
			t.Fatalf("TTY path status exit=%d", code)
		}
		if !strings.Contains(ttyOut.String(), "\x1b[") {
			t.Fatalf("TTY path status expected ANSI styling, got plain:\n%q", ttyOut.String())
		}
	})
}

func TestReviewFixInitApplyForeignPreservedLocalizationAndConfigKeyRedaction(t *testing.T) {
	ctx := context.Background()
	tr, _ := i18n.NewEmbedTranslator("")

	// 1. zh-CN init --apply must localize Binary.Action ("installed") and ConfigAction ("created"/"unchanged"),
	//    display foreign_preserved on both wired and skipped_not_detected hosts, and surface SkillError != "" even when SkillStatus != "error".
	iStub := &stubInitUseCase{
		applyRep: port.InitApplyReport{
			OK:           true,
			ConfigAction: "unchanged",
			Binary:       port.BinaryInstallResult{Action: "installed"},
			Hosts: []port.InitHostResult{
				{Host: "claude", Status: "wired", SkillStatus: "foreign_preserved"},
				{Host: "agy", Status: "skipped_not_detected", SkillStatus: "foreign_preserved"},
				{Host: "codex", Status: "wired", SkillStatus: "warning", SkillError: "non-fatal skill token=sk-secret777777"},
			},
		},
		applyCode: 0,
	}
	rInit := NewRunner(Deps{Init: iStub, Translator: tr})
	var out, errBuf bytes.Buffer
	if code := rInit.Run(ctx, []string{"init", "--apply"}, nil, &out, &errBuf, map[string]string{"AGENT_HUD_LOCALE": "zh-CN"}); code != 0 {
		t.Fatalf("init --apply code=%d", code)
	}
	s := out.String()
	for _, rawEng := range []string{"installed", "unchanged"} {
		if strings.Contains(s, rawEng) {
			t.Errorf("zh-CN init --apply leaked unlocalized token %q:\n%s", rawEng, s)
		}
	}
	if strings.Count(s, "已保留第三方文件") < 2 {
		t.Fatalf("init --apply must show foreign_preserved on both wired and skipped_not_detected rows:\n%s", s)
	}
	if errBuf.Len() == 0 || strings.Contains(errBuf.String(), "sk-secret777777") {
		t.Fatalf("init --apply must emit redacted stderr warning when SkillError != \"\": %q", errBuf.String())
	}

	// 2. config apply --verbose must redact sensitive secrets inside ChangedKeys/RemovedKeys.
	cStub := &stubConfigAll{
		applyRes: port.ConfigPatchResult{
			OK:          true,
			Changed:     true,
			Scope:       "global",
			Path:        "/tmp/config.jsonc",
			ChangedKeys: []string{"pricing.overrides.sk-secret888888.input"},
			RemovedKeys: []string{"customSegments.user@example.com"},
		},
	}
	rCfg := NewRunner(Deps{Config: cStub, Translator: tr})
	out.Reset()
	errBuf.Reset()
	if code := rCfg.Run(ctx, []string{"--verbose", "config", "apply", "--set", "preset=compact"}, nil, &out, &errBuf, map[string]string{"AGENT_HUD_LOCALE": "en"}); code != 0 {
		t.Fatalf("config apply --verbose code=%d", code)
	}
	if strings.Contains(out.String(), "sk-secret888888") || strings.Contains(out.String(), "user@example.com") {
		t.Fatalf("config apply --verbose leaked secret in key names:\n%s", out.String())
	}
}
