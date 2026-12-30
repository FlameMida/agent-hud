package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/FlameMida/agent-hud/internal/adapter/inbound/tui"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/i18n"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/jsonc"
	"github.com/FlameMida/agent-hud/internal/app"
	"github.com/FlameMida/agent-hud/internal/domain/config"
	"github.com/FlameMida/agent-hud/internal/port"
)

func newIsolatedCLIEnv(t *testing.T, extra map[string]string) map[string]string {
	t.Helper()
	tmp := t.TempDir()
	env := map[string]string{
		"HOME":            tmp,
		"XDG_CONFIG_HOME": filepath.Join(tmp, "xdg-cfg"),
		"XDG_CACHE_HOME":  filepath.Join(tmp, "xdg-cache"),
		"XDG_DATA_HOME":   filepath.Join(tmp, "xdg-data"),
		"PATH":            "",
	}
	for k, v := range extra {
		env[k] = v
	}
	return env
}

func assertSingleLineJSONError(t *testing.T, label string, code int, stdout, stderr string) {
	t.Helper()
	if code != 2 {
		t.Fatalf("%s: exit=%d want 2 (stdout=%q stderr=%q)", label, code, stdout, stderr)
	}
	if stderr != "" {
		t.Fatalf("%s: expected empty stderr in JSON mode, got %q", label, stderr)
	}
	trimmed := strings.TrimSpace(stdout)
	lines := strings.Split(trimmed, "\n")
	if trimmed == "" || len(lines) != 1 {
		t.Fatalf("%s: expected single-line JSON on stdout, got %q", label, stdout)
	}
	var obj map[string]any
	if err := json.Unmarshal([]byte(lines[0]), &obj); err != nil {
		t.Fatalf("%s: invalid JSON envelope %q: %v", label, lines[0], err)
	}
	if obj["ok"] != false || obj["errorCode"] != "invalid_args" {
		t.Fatalf("%s: unexpected JSON envelope %v", label, obj)
	}
}

type cobraSpyInspect struct {
	mu          sync.Mutex
	inspectReqs []port.InspectRequest
	listCalls   int
	report      port.InspectReport
}

func (s *cobraSpyInspect) Inspect(_ context.Context, req port.InspectRequest) (port.InspectReport, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.inspectReqs = append(s.inspectReqs, req)
	return s.report, nil
}

func (s *cobraSpyInspect) ListSessions(_ context.Context) ([]port.SessionSummary, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.listCalls++
	return []port.SessionSummary{{HostID: "claude", SessionID: "s-1", Model: "Opus 4.6"}}, nil
}

type cobraSpySync struct {
	mu   sync.Mutex
	reqs []port.SyncRequest
}

func (s *cobraSpySync) Sync(_ context.Context, req port.SyncRequest) (port.SyncReport, int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.reqs = append(s.reqs, req)
	return port.SyncReport{OK: true, Offline: req.Offline}, 0, nil
}

type cobraSpyConfig struct {
	mu        sync.Mutex
	setCalls  int
	unsetCnt  int
	undoCalls int
	resetCnt  int
	applyReqs []port.ConfigPatchRequest
}

func (s *cobraSpyConfig) Get(_, _ string) (string, error) { return "", nil }
func (s *cobraSpyConfig) Set(_ string, _ bool, _ []string) error {
	s.mu.Lock()
	s.setCalls++
	s.mu.Unlock()
	return nil
}
func (s *cobraSpyConfig) Unset(_ string, _ bool, _ []string) error {
	s.mu.Lock()
	s.unsetCnt++
	s.mu.Unlock()
	return nil
}
func (s *cobraSpyConfig) Undo(_ string, _ bool) error {
	s.mu.Lock()
	s.undoCalls++
	s.mu.Unlock()
	return nil
}
func (s *cobraSpyConfig) Reset(_ string, _ bool) error {
	s.mu.Lock()
	s.resetCnt++
	s.mu.Unlock()
	return nil
}
func (s *cobraSpyConfig) Schema() []byte { return []byte(`{}`) }
func (s *cobraSpyConfig) LoadEditable(_ string, _ bool) (port.EditableConfig, error) {
	return port.EditableConfig{Scope: "global", Exists: true}, nil
}
func (s *cobraSpyConfig) SaveDraft(_ string, _ bool, _, _ config.Profile, _ string, _ bool) (string, error) {
	return "", nil
}
func (s *cobraSpyConfig) Inspect(_ string, _ bool) (port.ConfigInspectReport, error) {
	return port.ConfigInspectReport{OK: true, Scope: "global", Valid: true}, nil
}
func (s *cobraSpyConfig) Apply(req port.ConfigPatchRequest) (port.ConfigPatchResult, error) {
	s.mu.Lock()
	s.applyReqs = append(s.applyReqs, req)
	s.mu.Unlock()
	return port.ConfigPatchResult{OK: true, Scope: "global", Changed: true}, nil
}
func (s *cobraSpyConfig) Themes() port.ThemeCatalogReport {
	return port.ThemeCatalogReport{OK: true}
}
func (s *cobraSpyConfig) PreviewDraft(_ context.Context, _ port.ConfigPreviewRequest) (port.ConfigPreviewReport, error) {
	return port.ConfigPreviewReport{OK: true}, nil
}
func (s *cobraSpyConfig) totalMutations() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.setCalls + s.unsetCnt + s.undoCalls + s.resetCnt + len(s.applyReqs)
}

type cobraSpyDoctor struct {
	diagCalls   atomic.Int32
	repairCalls atomic.Int32
}

func (s *cobraSpyDoctor) Diagnose(_ context.Context, _ string, _ string) (port.DoctorReport, error) {
	s.diagCalls.Add(1)
	return port.DoctorReport{OK: true, BinaryVersion: Version, ConfigValid: true, SmokeRenderOK: true}, nil
}

func (s *cobraSpyDoctor) Repair(_ context.Context, _ string, _ string) (port.RepairReport, error) {
	s.repairCalls.Add(1)
	return port.RepairReport{OK: true}, nil
}

type cobraSpyUninstall struct {
	planCalls  atomic.Int32
	applyCalls atomic.Int32
}

func (s *cobraSpyUninstall) Plan(_ context.Context, _ port.UninstallRequest) (port.UninstallPlan, error) {
	s.planCalls.Add(1)
	return port.UninstallPlan{OK: true}, nil
}

func (s *cobraSpyUninstall) Apply(_ context.Context, _ port.UninstallRequest) (port.UninstallReport, int, error) {
	s.applyCalls.Add(1)
	return port.UninstallReport{OK: true}, 0, nil
}

type cobraSpyPath struct {
	statusCalls    atomic.Int32
	installCalls   atomic.Int32
	uninstallCalls atomic.Int32
}

func (s *cobraSpyPath) Status(_ context.Context, _ map[string]string) (port.PathConfigReport, error) {
	s.statusCalls.Add(1)
	return port.PathConfigReport{OK: true, Operation: "status", Action: "configured"}, nil
}
func (s *cobraSpyPath) Install(_ context.Context, _ map[string]string, _ port.PathInstallOptions) (port.PathConfigReport, int, error) {
	s.installCalls.Add(1)
	return port.PathConfigReport{OK: true, Operation: "install", Action: "installed"}, 0, nil
}
func (s *cobraSpyPath) Uninstall(_ context.Context, _ map[string]string) (port.PathConfigReport, int, error) {
	s.uninstallCalls.Add(1)
	return port.PathConfigReport{OK: true, Operation: "uninstall", Action: "removed"}, 0, nil
}

type cobraSpyConfigStore struct {
	base port.ConfigStore
	mu   sync.Mutex
	cwds []string
}

func (s *cobraSpyConfigStore) LoadEffective(cwd string, overridePath string) (config.Profile, []config.SecurityWarning, error) {
	s.mu.Lock()
	s.cwds = append(s.cwds, cwd)
	s.mu.Unlock()
	if s.base != nil {
		return s.base.LoadEffective(cwd, overridePath)
	}
	p, _ := config.PresetProfile("full")
	return p, nil, nil
}
func (s *cobraSpyConfigStore) Set(p bool, cwd string, kvs map[string]string) error {
	return s.base.Set(p, cwd, kvs)
}
func (s *cobraSpyConfigStore) Unset(p bool, cwd string, keys []string) error {
	return s.base.Unset(p, cwd, keys)
}
func (s *cobraSpyConfigStore) Undo(p bool, cwd string) error  { return s.base.Undo(p, cwd) }
func (s *cobraSpyConfigStore) Reset(p bool, cwd string) error { return s.base.Reset(p, cwd) }
func (s *cobraSpyConfigStore) SchemaJSON() []byte             { return s.base.SchemaJSON() }
func (s *cobraSpyConfigStore) LoadEditable(p bool, cwd string) (port.EditableConfig, error) {
	return s.base.LoadEditable(p, cwd)
}
func (s *cobraSpyConfigStore) SaveDraft(p bool, cwd string, b, d config.Profile, sha string, f bool) (string, error) {
	return s.base.SaveDraft(p, cwd, b, d, sha, f)
}

func TestCobraRootHelpGroupsHiddenAndAllCommandsFiveLocales(t *testing.T) {
	ctx := context.Background()
	allCommandPaths := [][]string{
		{},
		{"setup"},
		{"config"},
		{"config", "inspect"},
		{"config", "apply"},
		{"config", "themes"},
		{"config", "preview"},
		{"config", "get"},
		{"config", "set"},
		{"config", "unset"},
		{"config", "undo"},
		{"config", "reset"},
		{"config", "schema"},
		{"inspect"},
		{"preview"},
		{"doctor"},
		{"update"},
		{"init"},
		{"wire"},
		{"unwire"},
		{"path"},
		{"path", "status"},
		{"path", "install"},
		{"path", "uninstall"},
		{"sync"},
		{"uninstall"},
		{"version"},
		{"completion"},
		{"completion", "bash"},
		{"completion", "zsh"},
		{"completion", "fish"},
		{"completion", "powershell"},
		{"help"},
	}

	locales := []struct {
		tag           string
		wantCoreGroup string
	}{
		{"en", "Core Commands"},
		{"zh-CN", "常用命令"},
		{"zh-TW", "參數"},
		{"ja", "主要コマンド"},
		{"ko", "주요 명령어"},
	}

	for _, lc := range locales {
		t.Run("locale_"+lc.tag, func(t *testing.T) {
			env := newIsolatedCLIEnv(t, map[string]string{
				"AGENT_HUD_LOCALE": lc.tag,
			})

			for _, cmdPath := range allCommandPaths {
				args := append(append([]string(nil), cmdPath...), "--help")
				var stdout, stderr bytes.Buffer
				code := Run(ctx, args, strings.NewReader(""), &stdout, &stderr, env)
				if code != 0 {
					t.Fatalf("[%s] %v: exit=%d want 0 (stdout=%q stderr=%q)", lc.tag, args, code, stdout.String(), stderr.String())
				}
				if stderr.Len() != 0 {
					t.Fatalf("[%s] %v: expected empty stderr, got %q", lc.tag, args, stderr.String())
				}
				out := stdout.String()
				if strings.TrimSpace(out) == "" {
					t.Fatalf("[%s] %v: expected non-empty help output", lc.tag, args)
				}
				for _, rawKey := range []string{"cli.help.", "cli.flag.", "cli.err."} {
					if strings.Contains(out, rawKey) {
						t.Fatalf("[%s] %v: leaked raw i18n key %q:\n%s", lc.tag, args, rawKey, out)
					}
				}
				if lc.tag != "en" {
					for _, boilerplate := range []string{"Available Commands:", "help for ", "Global Flags:", "Additional help topics:"} {
						if strings.Contains(out, boilerplate) {
							t.Fatalf("[%s] %v: leaked untranslated Cobra boilerplate %q:\n%s", lc.tag, args, boilerplate, out)
						}
					}
				}
				if len(cmdPath) == 0 {
					if !strings.Contains(out, lc.wantCoreGroup) {
						t.Fatalf("[%s] root --help missing expected localized marker %q:\n%s", lc.tag, lc.wantCoreGroup, out)
					}
					if !strings.Contains(out, "-p, --popup") {
						t.Fatalf("[%s] root --help missing -p, --popup:\n%s", lc.tag, out)
					}
					for _, pubCmd := range []string{"setup", "config", "inspect", "preview", "doctor", "update", "init", "wire", "unwire", "path", "sync", "uninstall", "version", "completion", "help"} {
						if !strings.Contains(out, pubCmd) {
							t.Fatalf("[%s] root --help missing public command %q:\n%s", lc.tag, pubCmd, out)
						}
					}
					for _, hidden := range []string{"render", "hook", "daemon", "mcp"} {
						for _, line := range strings.Split(out, "\n") {
							trimmed := strings.TrimSpace(line)
							if trimmed == hidden || strings.HasPrefix(trimmed, hidden+" ") {
								t.Fatalf("[%s] root --help leaked hidden internal command %q in line %q", lc.tag, hidden, line)
							}
						}
					}
				}
				if len(cmdPath) == 1 && cmdPath[0] == "update" {
					for _, hiddenFlag := range []string{"--post-apply", "--from-version", "--expected-version", "--expected-sha256", "--background"} {
						if strings.Contains(out, hiddenFlag) {
							t.Fatalf("[%s] update --help leaked hidden flag %q:\n%s", lc.tag, hiddenFlag, out)
						}
					}
					for _, pubFlag := range []string{"--check", "--force", "--offline", "--host", "--config", "--cwd", "--json", "-h, --help", "--verbose"} {
						if !strings.Contains(out, pubFlag) {
							t.Fatalf("[%s] update --help missing public flag %q:\n%s", lc.tag, pubFlag, out)
						}
					}
				}
				if len(cmdPath) == 1 && cmdPath[0] == "config" {
					for _, sub := range []string{"inspect", "apply", "themes", "preview", "get", "set", "unset", "undo", "reset", "schema"} {
						if !strings.Contains(out, sub) {
							t.Fatalf("[%s] config --help missing subcommand %q:\n%s", lc.tag, sub, out)
						}
					}
					for _, fl := range []string{"--project", "--wizard", "--no-modify-path", "-h, --help", "--verbose"} {
						if !strings.Contains(out, fl) {
							t.Fatalf("[%s] config --help missing flag %q:\n%s", lc.tag, fl, out)
						}
					}
				}
			}

			// version --bogus must exit 2
			var outBuf, errBuf bytes.Buffer
			if code := Run(ctx, []string{"version", "--bogus"}, nil, &outBuf, &errBuf, env); code != 2 {
				t.Fatalf("[%s] version --bogus exit=%d want 2 (out=%q err=%q)", lc.tag, code, outBuf.String(), errBuf.String())
			}
		})
	}

	// Empty args (nil and []string{}) must NOT fall back to os.Args[1:] on both cli.Run and Runner.Run.
	t.Run("empty_args_isolated_from_os_Args", func(t *testing.T) {
		origOSArgs := os.Args
		os.Args = []string{"agent-hud", "uninstall", "--apply"}
		defer func() { os.Args = origOSArgs }()

		env := newIsolatedCLIEnv(t, map[string]string{"LANG": "en_US.UTF-8"})
		tr, _ := i18n.NewEmbedTranslator("")
		uninstSpy := &cobraSpyUninstall{}
		runner := NewRunner(Deps{
			Uninstall:  uninstSpy,
			Translator: tr,
		})

		for _, tc := range []struct {
			name string
			args []string
		}{
			{"nil", nil},
			{"empty", []string{}},
		} {
			var out1, err1 bytes.Buffer
			if code := Run(ctx, tc.args, nil, &out1, &err1, env); code != 0 || err1.Len() != 0 || !strings.Contains(out1.String(), "Core Commands") {
				t.Fatalf("cli.Run(%s): exit=%d stderr=%q stdout=%q", tc.name, code, err1.String(), out1.String())
			}
			var out2, err2 bytes.Buffer
			if code := runner.Run(ctx, tc.args, nil, &out2, &err2, env); code != 0 || err2.Len() != 0 || !strings.Contains(out2.String(), "Core Commands") {
				t.Fatalf("Runner.Run(%s): exit=%d stderr=%q stdout=%q", tc.name, code, err2.String(), out2.String())
			}
		}
		if uninstSpy.applyCalls.Load() != 0 || uninstSpy.planCalls.Load() != 0 {
			t.Fatalf("empty args unexpectedly invoked uninstall: apply=%d plan=%d", uninstSpy.applyCalls.Load(), uninstSpy.planCalls.Load())
		}
	})
}

func TestCobraShortcutsCompatGuardsAndJSONBool(t *testing.T) {
	ctx := context.Background()
	tr, _ := i18n.NewEmbedTranslator("")

	t.Run("popup_shortcuts_and_popup_false_json", func(t *testing.T) {
		env := newIsolatedCLIEnv(t, nil)
		inspSpy := &cobraSpyInspect{
			report: port.InspectReport{HostID: "claude", SessionID: "s-popup"},
		}
		runner := NewRunner(Deps{
			Inspect:    inspSpy,
			Translator: tr,
			IsTTY:      func(_ io.Reader, _ io.Writer) bool { return false },
		})

		for _, args := range [][]string{
			{"-p", "--json"},
			{"-p", "--plain"},
			{"-p", "--sessions", "--json"},
			{"--verbose", "-p", "--json"},
		} {
			var out, errBuf bytes.Buffer
			code := runner.Run(ctx, args, strings.NewReader(""), &out, &errBuf, env)
			if code != 0 {
				t.Fatalf("%v: exit=%d want 0 (out=%q err=%q)", args, code, out.String(), errBuf.String())
			}
		}
		if len(inspSpy.inspectReqs) != 3 || inspSpy.listCalls != 1 {
			t.Fatalf("expected 3 inspect + 1 list calls, got %d / %d", len(inspSpy.inspectReqs), inspSpy.listCalls)
		}

		// -p --help prints inspect help on stdout, exit 0, zero new Inspect calls.
		var helpOut, helpErr bytes.Buffer
		if code := runner.Run(ctx, []string{"-p", "--help"}, nil, &helpOut, &helpErr, env); code != 0 || helpErr.Len() != 0 || !strings.Contains(helpOut.String(), "--sessions") {
			t.Fatalf("-p --help: exit=%d out=%q err=%q", code, helpOut.String(), helpErr.String())
		}
		if len(inspSpy.inspectReqs) != 3 {
			t.Fatalf("-p --help should not call Inspect")
		}

		// --popup=false --json -> single-line JSON error envelope, empty stderr, exit 2.
		var jOut, jErr bytes.Buffer
		code := runner.Run(ctx, []string{"--popup=false", "--json"}, nil, &jOut, &jErr, env)
		assertSingleLineJSONError(t, "--popup=false --json", code, jOut.String(), jErr.String())
		if len(inspSpy.inspectReqs) != 3 {
			t.Fatalf("--popup=false should not call Inspect")
		}
	})

	t.Run("single_dash_compat_and_flag_shaped_values_preserved", func(t *testing.T) {
		env := newIsolatedCLIEnv(t, nil)
		// doctor -host all -json
		var docOut, docErr bytes.Buffer
		if code := Run(ctx, []string{"doctor", "-host", "all", "-json"}, nil, &docOut, &docErr, env); code != 0 {
			t.Fatalf("doctor -host all -json exit=%d err=%q", code, docErr.String())
		}
		var docRep port.DoctorReport
		if err := json.Unmarshal(docOut.Bytes(), &docRep); err != nil {
			t.Fatalf("doctor -host all -json invalid JSON: %v\n%s", err, docOut.String())
		}

		// config -project launches Studio with Project=true
		cfgSpy := &cobraSpyConfig{}
		var studioProject bool
		var studioCalls int
		inspSpy := &cobraSpyInspect{}
		syncSpy := &cobraSpySync{}
		runner := NewRunner(Deps{
			Config:     cfgSpy,
			Inspect:    inspSpy,
			Sync:       syncSpy,
			Translator: tr,
			IsTTY:      func(_ io.Reader, _ io.Writer) bool { return true },
			RunStudio: func(_ context.Context, _ tui.Deps, opts tui.StudioOptions, _ io.Reader, _ io.Writer) (bool, error) {
				studioCalls++
				studioProject = opts.Project
				return false, nil
			},
		})
		var out, errBuf bytes.Buffer
		if code := runner.Run(ctx, []string{"config", "-project"}, strings.NewReader(""), &out, &errBuf, env); code != 0 {
			t.Fatalf("config -project exit=%d err=%q", code, errBuf.String())
		}
		if studioCalls != 1 || !studioProject {
			t.Fatalf("config -project expected RunStudio(Project=true), got calls=%d project=%v", studioCalls, studioProject)
		}

		// Flag-shaped values must NEVER be rewritten!
		out.Reset()
		errBuf.Reset()
		if code := runner.Run(ctx, []string{"inspect", "--session", "-json", "--plain"}, nil, &out, &errBuf, env); code != 0 {
			t.Fatalf("inspect --session -json --plain exit=%d err=%q", code, errBuf.String())
		}
		out.Reset()
		errBuf.Reset()
		if code := runner.Run(ctx, []string{"inspect", "--session", "-test.v", "--plain"}, nil, &out, &errBuf, env); code != 0 {
			t.Fatalf("inspect --session -test.v --plain exit=%d err=%q", code, errBuf.String())
		}
		if len(inspSpy.inspectReqs) != 2 || inspSpy.inspectReqs[0].SessionID != "-json" || inspSpy.inspectReqs[1].SessionID != "-test.v" {
			t.Fatalf("unexpected captured SessionIDs: %+v", inspSpy.inspectReqs)
		}

		out.Reset()
		errBuf.Reset()
		if code := runner.Run(ctx, []string{"sync", "--cwd", "-project", "--offline"}, nil, &out, &errBuf, env); code != 0 {
			t.Fatalf("sync --cwd -project --offline exit=%d err=%q", code, errBuf.String())
		}
		if len(syncSpy.reqs) != 1 || syncSpy.reqs[0].CWD != "-project" {
			t.Fatalf("unexpected captured sync CWD: %+v", syncSpy.reqs)
		}

		// --set a=x,y must NOT split on comma (StringArrayVar, not StringSliceVar).
		out.Reset()
		errBuf.Reset()
		if code := runner.Run(ctx, []string{"config", "apply", "--set", "a=x,y"}, nil, &out, &errBuf, env); code != 0 {
			t.Fatalf("config apply --set a=x,y exit=%d err=%q", code, errBuf.String())
		}
		if len(cfgSpy.applyReqs) != 1 || cfgSpy.applyReqs[0].Set["a"] != "x,y" {
			t.Fatalf("config apply --set a=x,y expected Set[a]=x,y, got %+v", cfgSpy.applyReqs)
		}
	})

	t.Run("anti_miswrite_guards_root_prefix_positional_help_cancel_and_gotest", func(t *testing.T) {
		env := newIsolatedCLIEnv(t, nil)
		cfgDir := filepath.Join(env["XDG_CONFIG_HOME"], "agent-hud")
		if err := os.MkdirAll(cfgDir, 0o700); err != nil {
			t.Fatalf("mkdir cfgDir: %v", err)
		}
		origCfg := []byte("{\"preset\":\"full\"}\n")
		origUndo := []byte("{\"preset\":\"zen\"}\n")
		cfgFile := filepath.Join(cfgDir, "config.jsonc")
		undoFile := filepath.Join(cfgDir, "config.undo.jsonc")
		if err := os.WriteFile(cfgFile, origCfg, 0o600); err != nil {
			t.Fatalf("write config: %v", err)
		}
		if err := os.WriteFile(undoFile, origUndo, 0o600); err != nil {
			t.Fatalf("write undo: %v", err)
		}

		cfgSpy := &cobraSpyConfig{}
		docSpy := &cobraSpyDoctor{}
		uninstSpy := &cobraSpyUninstall{}
		pathSpy := &cobraSpyPath{}
		runner := NewRunner(Deps{
			Config:     cfgSpy,
			Doctor:     docSpy,
			Repair:     docSpy,
			Uninstall:  uninstSpy,
			Path:       pathSpy,
			Translator: tr,
		})

		cases := []struct {
			args       []string
			wantJSON   bool
			bothLayers bool
		}{
			{[]string{"--apply=true", "uninstall"}, false, true},
			{[]string{"--fix=true", "doctor"}, false, true},
			{[]string{"--project=true", "config", "reset"}, false, true},
			{[]string{"--json=true", "path", "uninstall"}, true, true},
			{[]string{"-apply=true", "uninstall"}, false, true},
			{[]string{"--", "uninstall"}, false, true},
			{[]string{"--help", "uninstall", "--apply"}, false, true},
			{[]string{"config", "--project", "reset"}, false, false},
			{[]string{"config", "--cwd", "/tmp/project", "reset"}, false, false},
			{[]string{"config", "--json=true", "reset"}, true, false},
			{[]string{"config", "--json=true", "undo"}, true, false},
			{[]string{"path", "--json=true", "uninstall"}, true, false},
			{[]string{"config", "--help", "--verbose", "reset", "--help=false"}, false, false},
			{[]string{"config", "--help", "--verbose", "undo", "--help=false"}, false, false},
			{[]string{"path", "--help", "--verbose", "uninstall", "--help=false"}, false, false},
			{[]string{"config", "reset", "--help", "--help=false"}, false, false},
			{[]string{"config", "undo", "-h", "--help=false"}, false, false},
			{[]string{"path", "uninstall", "--help", "--help=false"}, false, false},
			{[]string{"config", "reset", "--help", "-hh=false"}, false, false},
			{[]string{"config", "undo", "-hh=0"}, false, false},
			{[]string{"path", "uninstall", "-hh=f"}, false, false},
			{[]string{"config", "reset", "-test.v"}, false, false},
			{[]string{"config", "undo", "-test.run=Example"}, false, false},
			{[]string{"path", "uninstall", "-test.v", "--json"}, true, false},
			{[]string{"uninstall", "--apply", "-test.v"}, false, false},
		}

		for _, tc := range cases {
			var out, errBuf bytes.Buffer
			code := runner.Run(ctx, tc.args, nil, &out, &errBuf, env)
			if tc.wantJSON {
				assertSingleLineJSONError(t, "Runner.Run "+strings.Join(tc.args, " "), code, out.String(), errBuf.String())
			} else if code != 2 {
				t.Fatalf("Runner.Run %v: exit=%d want 2 (out=%q err=%q)", tc.args, code, out.String(), errBuf.String())
			}

			if tc.bothLayers {
				var out2, err2 bytes.Buffer
				code2 := Run(ctx, tc.args, nil, &out2, &err2, env)
				if tc.wantJSON {
					assertSingleLineJSONError(t, "cli.Run "+strings.Join(tc.args, " "), code2, out2.String(), err2.String())
				} else if code2 != 2 {
					t.Fatalf("cli.Run %v: exit=%d want 2 (out=%q err=%q)", tc.args, code2, out2.String(), err2.String())
				}
			}
		}

		if cfgSpy.totalMutations() != 0 || docSpy.diagCalls.Load() != 0 || docSpy.repairCalls.Load() != 0 ||
			uninstSpy.planCalls.Load() != 0 || uninstSpy.applyCalls.Load() != 0 ||
			pathSpy.statusCalls.Load() != 0 || pathSpy.installCalls.Load() != 0 || pathSpy.uninstallCalls.Load() != 0 {
			t.Fatalf("guard failure: business call leaked (cfg=%d diag=%d repair=%d uninst=%d/%d path=%d/%d/%d)",
				cfgSpy.totalMutations(), docSpy.diagCalls.Load(), docSpy.repairCalls.Load(),
				uninstSpy.planCalls.Load(), uninstSpy.applyCalls.Load(),
				pathSpy.statusCalls.Load(), pathSpy.installCalls.Load(), pathSpy.uninstallCalls.Load())
		}
		gotCfg, _ := os.ReadFile(cfgFile)
		gotUndo, _ := os.ReadFile(undoFile)
		if !bytes.Equal(gotCfg, origCfg) || !bytes.Equal(gotUndo, origUndo) {
			t.Fatalf("on-disk config/undo modified by blocked commands: cfg=%q undo=%q", string(gotCfg), string(gotUndo))
		}
	})

	t.Run("flags_changed_explicitness_sha256_and_sync_cwd", func(t *testing.T) {
		for _, scope := range []string{"global", "project"} {
			t.Run(scope, func(t *testing.T) {
				tmp := t.TempDir()
				cfgDir := filepath.Join(tmp, "xdg-cfg", "agent-hud")
				wsDir := filepath.Join(tmp, "ws")
				_ = os.MkdirAll(cfgDir, 0o700)
				_ = os.MkdirAll(wsDir, 0o700)
				env := map[string]string{
					"HOME":            tmp,
					"XDG_CONFIG_HOME": filepath.Join(tmp, "xdg-cfg"),
					"XDG_CACHE_HOME":  filepath.Join(tmp, "xdg-cache"),
					"XDG_DATA_HOME":   filepath.Join(tmp, "xdg-data"),
					"PWD":             wsDir,
				}
				cfgPath := filepath.Join(cfgDir, "config.jsonc")
				undoPath := filepath.Join(cfgDir, "config.undo.jsonc")
				extraFlags := []string{}
				if scope == "project" {
					cfgPath = filepath.Join(wsDir, ".agent-hud.jsonc")
					undoPath = filepath.Join(wsDir, ".agent-hud.undo.jsonc")
					extraFlags = []string{"--project", "--cwd", wsDir}
				}
				origCfg := []byte("{\"theme\":{\"name\":\"tokyo-night\"}}\n")
				origUndo := []byte("{\"theme\":{\"name\":\"default\"}}\n")
				_ = os.WriteFile(cfgPath, origCfg, 0o600)
				_ = os.WriteFile(undoPath, origUndo, 0o600)

				// Explicit empty --expected-sha256= must fail with config_conflict (exit 1) and keep both config & undo untouched.
				argsConflict := append([]string{"config", "apply", "--set", "theme.name=nord", "--expected-sha256=", "--json"}, extraFlags...)
				var out, errBuf bytes.Buffer
				code := Run(ctx, argsConflict, nil, &out, &errBuf, env)
				if code != 1 {
					t.Fatalf("[%s] explicit empty expected-sha256 exit=%d want 1 (out=%q err=%q)", scope, code, out.String(), errBuf.String())
				}
				var errObj map[string]any
				if err := json.Unmarshal([]byte(strings.TrimSpace(out.String())), &errObj); err != nil || errObj["errorCode"] != "config_conflict" {
					t.Fatalf("[%s] expected config_conflict JSON, got %q", scope, out.String())
				}
				afterCfg, _ := os.ReadFile(cfgPath)
				afterUndo, _ := os.ReadFile(undoPath)
				if !bytes.Equal(afterCfg, origCfg) || !bytes.Equal(afterUndo, origUndo) {
					t.Fatalf("[%s] config or undo mutated on conflict: cfg=%q undo=%q", scope, string(afterCfg), string(afterUndo))
				}

				// Omitting --expected-sha256 succeeds (exit 0) and updates config.
				argsOK := append([]string{"config", "apply", "--set", "theme.name=nord", "--json"}, extraFlags...)
				out.Reset()
				errBuf.Reset()
				if code := Run(ctx, argsOK, nil, &out, &errBuf, env); code != 0 {
					t.Fatalf("[%s] apply without expected-sha256 exit=%d want 0 (out=%q err=%q)", scope, code, out.String(), errBuf.String())
				}
				updatedCfg, _ := os.ReadFile(cfgPath)
				if !strings.Contains(string(updatedCfg), `"nord"`) {
					t.Fatalf("[%s] expected config updated to nord, got %q", scope, string(updatedCfg))
				}
			})
		}

		// sync --cwd="" clears PWD; sync --cwd "/tmp/repo " preserves trailing space.
		syncSpy := &cobraSpySync{}
		runner := NewRunner(Deps{Sync: syncSpy, Translator: tr})
		env := newIsolatedCLIEnv(t, map[string]string{"PWD": "/default/pwd"})
		var out, errBuf bytes.Buffer
		if code := runner.Run(ctx, []string{"sync", "--cwd=", "--offline"}, nil, &out, &errBuf, env); code != 0 {
			t.Fatalf("sync --cwd= exit=%d err=%q", code, errBuf.String())
		}
		if code := runner.Run(ctx, []string{"sync", "--cwd", "/tmp/repo ", "--offline"}, nil, &out, &errBuf, env); code != 0 {
			t.Fatalf("sync --cwd trailing space exit=%d err=%q", code, errBuf.String())
		}
		if len(syncSpy.reqs) != 2 || syncSpy.reqs[0].CWD != "" || syncSpy.reqs[1].CWD != "/tmp/repo " {
			t.Fatalf("unexpected sync CWD captures: %+v", syncSpy.reqs)
		}
	})

	t.Run("wantsJSONEnvelope_parsebool_nil_writers_and_bare_path", func(t *testing.T) {
		env := newIsolatedCLIEnv(t, nil)
		// doctor --json=T extra & config apply --json=True extra -> single-line JSON error envelope, empty stderr, exit 2
		for _, args := range [][]string{
			{"doctor", "--json=T", "extra"},
			{"config", "apply", "--json=True", "extra"},
			{"path", "--json"},
		} {
			var out, errBuf bytes.Buffer
			code := Run(ctx, args, nil, &out, &errBuf, env)
			assertSingleLineJSONError(t, strings.Join(args, " "), code, out.String(), errBuf.String())
		}

		// doctor --json=False extra & doctor -- --json -> human stderr error, stdout empty, exit 2
		for _, args := range [][]string{
			{"doctor", "--json=False", "extra"},
			{"doctor", "--", "--json"},
			{"path"},
		} {
			var out, errBuf bytes.Buffer
			code := Run(ctx, args, nil, &out, &errBuf, env)
			if code != 2 {
				t.Fatalf("%v: exit=%d want 2 (out=%q err=%q)", args, code, out.String(), errBuf.String())
			}
			if out.Len() != 0 {
				t.Fatalf("%v: expected empty stdout for human error, got %q", args, out.String())
			}
			if strings.TrimSpace(errBuf.String()) == "" {
				t.Fatalf("%v: expected human error message on stderr", args)
			}
		}

		// nil stdout/stderr must not panic.
		if code := Run(ctx, []string{"doctor", "--json=T", "extra"}, nil, nil, nil, env); code != 2 {
			t.Fatalf("nil writers exit=%d want 2", code)
		}
	})
}

func TestCobraCompletionScriptsAndHiddenIsolation(t *testing.T) {
	ctx := context.Background()
	env := newIsolatedCLIEnv(t, map[string]string{"LANG": "en_US.UTF-8"})

	for _, shell := range []string{"bash", "zsh", "fish", "powershell"} {
		var out, errBuf bytes.Buffer
		code := Run(ctx, []string{"completion", shell}, nil, &out, &errBuf, env)
		if code != 0 {
			t.Fatalf("completion %s exit=%d want 0 (err=%q)", shell, code, errBuf.String())
		}
		if errBuf.Len() != 0 || !strings.Contains(out.String(), "agent-hud") {
			t.Fatalf("completion %s invalid output: outLen=%d err=%q", shell, out.Len(), errBuf.String())
		}
	}

	// __complete "" must not leak hidden internal commands.
	var compRootOut, compRootErr bytes.Buffer
	if code := Run(ctx, []string{"__complete", ""}, nil, &compRootOut, &compRootErr, env); code != 0 {
		t.Fatalf("__complete \"\" exit=%d err=%q", code, compRootErr.String())
	}
	for _, line := range strings.Split(compRootOut.String(), "\n") {
		cand := strings.TrimSpace(strings.Split(line, "\t")[0])
		switch cand {
		case "render", "hook", "daemon", "mcp":
			t.Fatalf("__complete \"\" leaked internal command %q:\n%s", cand, compRootOut.String())
		}
	}

	// __complete update -- must not leak hidden internal flags.
	var compUpdOut, compUpdErr bytes.Buffer
	if code := Run(ctx, []string{"__complete", "update", "--"}, nil, &compUpdOut, &compUpdErr, env); code != 0 {
		t.Fatalf("__complete update -- exit=%d err=%q", code, compUpdErr.String())
	}
	out := compUpdOut.String()
	for _, hidden := range []string{"--post-apply", "--from-version", "--expected-version", "--expected-sha256", "--background"} {
		if strings.Contains(out, hidden) {
			t.Fatalf("__complete update -- leaked hidden flag %q:\n%s", hidden, out)
		}
	}
	if !strings.Contains(out, "--check") {
		t.Fatalf("__complete update -- missing --check:\n%s", out)
	}
}

func TestCobraLocaleAutoDetectAutoOverrideAndInspectNoWorkspaceIsolation(t *testing.T) {
	ctx := context.Background()

	runRootHelp := func(t *testing.T, cfgContent string, envExtra map[string]string) string {
		t.Helper()
		env := newIsolatedCLIEnv(t, envExtra)
		if cfgContent != "" {
			cfgDir := filepath.Join(env["XDG_CONFIG_HOME"], "agent-hud")
			_ = os.MkdirAll(cfgDir, 0o700)
			_ = os.WriteFile(filepath.Join(cfgDir, "config.jsonc"), []byte(cfgContent), 0o600)
		}
		var out, errBuf bytes.Buffer
		code := Run(ctx, []string{"--help"}, nil, &out, &errBuf, env)
		if code != 0 || errBuf.Len() != 0 {
			t.Fatalf("root --help exit=%d err=%q out=%q", code, errBuf.String(), out.String())
		}
		return out.String()
	}

	for _, cfgCase := range []struct {
		name    string
		content string
	}{
		{"missing_config", ""},
		{"corrupt_config", "{ broken jsonc !!!"},
	} {
		t.Run(cfgCase.name, func(t *testing.T) {
			if out := runRootHelp(t, cfgCase.content, map[string]string{"LANG": "zh_CN.UTF-8"}); !strings.Contains(out, "常用命令") || !strings.Contains(out, "全局参数") {
				t.Fatalf("LANG=zh_CN.UTF-8 expected zh-CN help, got:\n%s", out)
			}
			if out := runRootHelp(t, cfgCase.content, map[string]string{"LANGUAGE": ":C.UTF-8:ja_JP.UTF-8:en"}); !strings.Contains(out, "主要コマンド") {
				t.Fatalf("LANGUAGE=:C.UTF-8:ja_JP.UTF-8:en expected ja help, got:\n%s", out)
			}
			if out := runRootHelp(t, cfgCase.content, map[string]string{"AGENT_HUD_SYSTEM_LOCALE": "zh-Hant-HK"}); !strings.Contains(out, "全域參數") {
				t.Fatalf("AGENT_HUD_SYSTEM_LOCALE=zh-Hant-HK expected zh-TW help, got:\n%s", out)
			}
			if out := runRootHelp(t, cfgCase.content, map[string]string{"AGENT_HUD_LOCALE": "auto", "LANG": "ja_JP.UTF-8"}); !strings.Contains(out, "主要コマンド") {
				t.Fatalf("AGENT_HUD_LOCALE=auto + LANG=ja expected ja help, got:\n%s", out)
			}
			if out := runRootHelp(t, cfgCase.content, map[string]string{"AGENT_HUD_LOCALE": "auto", "AGENT_HUD_SYSTEM_LOCALE": "zh-CN"}); !strings.Contains(out, "常用命令") {
				t.Fatalf("AGENT_HUD_LOCALE=auto + SYSTEM_LOCALE=zh-CN expected zh-CN help, got:\n%s", out)
			}
			if out := runRootHelp(t, cfgCase.content, nil); !strings.Contains(out, "Core Commands") {
				t.Fatalf("empty env expected en help, got:\n%s", out)
			}
		})
	}

	// Global config locale="ko" with auto/C.UTF-8/zz_ZZ.UTF-8 AGENT_HUD_LOCALE + LANG=ja -> must honor global "ko".
	for _, agentHUDLoc := range []string{"auto", "C.UTF-8", "zz_ZZ.UTF-8"} {
		out := runRootHelp(t, `{"locale":"ko"}`, map[string]string{
			"AGENT_HUD_LOCALE": agentHUDLoc,
			"LANG":             "ja_JP.UTF-8",
		})
		if !strings.Contains(out, "주요 명령어") {
			t.Fatalf("global locale=ko + AGENT_HUD_LOCALE=%s + LANG=ja expected ko help, got:\n%s", agentHUDLoc, out)
		}
	}

	// Explicit AGENT_HUD_LOCALE=ko overrides global zh-CN.
	if out := runRootHelp(t, `{"locale":"zh-CN"}`, map[string]string{"AGENT_HUD_LOCALE": "ko"}); !strings.Contains(out, "주요 명령어") {
		t.Fatalf("AGENT_HUD_LOCALE=ko should override global zh-CN, got:\n%s", out)
	}

	// inspect --plain (NoWorkspace) with PWD pointing to a "ja" workspace must NOT read non-empty cwd in ConfigStore.
	t.Run("inspect_no_workspace_never_reads_caller_cwd_config", func(t *testing.T) {
		tmp := t.TempDir()
		cfgDir := filepath.Join(tmp, "xdg-cfg", "agent-hud")
		wsDir := filepath.Join(tmp, "ws-ja")
		_ = os.MkdirAll(cfgDir, 0o700)
		_ = os.MkdirAll(wsDir, 0o700)
		_ = os.WriteFile(filepath.Join(wsDir, ".agent-hud.jsonc"), []byte(`{"locale":"ja"}`), 0o600)

		env := map[string]string{
			"HOME":            tmp,
			"XDG_CONFIG_HOME": filepath.Join(tmp, "xdg-cfg"),
			"XDG_CACHE_HOME":  filepath.Join(tmp, "xdg-cache"),
			"XDG_DATA_HOME":   filepath.Join(tmp, "xdg-data"),
			"PWD":             wsDir,
		}
		storeSpy := &cobraSpyConfigStore{base: jsonc.NewStore(cfgDir)}
		tr, _ := i18n.NewEmbedTranslator("")
		inspSpy := &cobraSpyInspect{
			report: port.InspectReport{
				HostID:          "claude",
				SessionID:       "s-noworkspace",
				EffectiveLocale: "",
			},
		}
		runner := NewRunner(Deps{
			Inspect:     inspSpy,
			Config:      app.NewConfigService(storeSpy),
			ConfigStore: storeSpy,
			Translator:  tr,
			IsTTY:       func(_ io.Reader, _ io.Writer) bool { return false },
		})

		var out, errBuf bytes.Buffer
		if code := runner.Run(ctx, []string{"inspect", "--plain"}, nil, &out, &errBuf, env); code != 0 {
			t.Fatalf("inspect --plain exit=%d err=%q", code, errBuf.String())
		}
		storeSpy.mu.Lock()
		cwds := append([]string(nil), storeSpy.cwds...)
		storeSpy.mu.Unlock()
		for _, c := range cwds {
			if c != "" {
				t.Fatalf("resolveCLILocale/inspect unexpectedly read non-empty cwd %q from ConfigStore (calls=%v)", c, cwds)
			}
		}
	})
}

func TestCobraMousetrapDisabledOnExecute(t *testing.T) {
	env := newIsolatedCLIEnv(t, map[string]string{"LANG": "en_US.UTF-8"})
	var out, errBuf bytes.Buffer
	code := Run(context.Background(), []string{"--help"}, nil, &out, &errBuf, env)
	if code != 0 {
		t.Fatalf("--help exit=%d err=%q", code, errBuf.String())
	}
	if cobra.MousetrapHelpText != "" {
		t.Fatalf("expected cobra.MousetrapHelpText == \"\", got %q", cobra.MousetrapHelpText)
	}
}

func TestCobraHotPathAndVersionZeroConstructCounter(t *testing.T) {
	env := newIsolatedCLIEnv(t, map[string]string{"LANG": "en_US.UTF-8"})
	tr, _ := i18n.NewEmbedTranslator("")
	runner := NewRunner(Deps{
		Translator: tr,
	})

	measure := func(label string, usePkgRun bool, args []string) (int, int) {
		var count atomic.Int32
		ctx := withRootCmdBuildObserver(context.Background(), func() {
			count.Add(1)
		})
		var out, errBuf bytes.Buffer
		var code int
		if usePkgRun {
			code = Run(ctx, args, strings.NewReader(""), &out, &errBuf, env)
		} else {
			code = runner.Run(ctx, args, strings.NewReader(""), &out, &errBuf, env)
		}
		return code, int(count.Load())
	}

	// Positive control: doctor --help must build Cobra exactly once on both cli.Run and Runner.Run.
	if code, cnt := measure("cli.Run doctor --help", true, []string{"doctor", "--help"}); code != 0 || cnt != 1 {
		t.Fatalf("cli.Run positive control doctor --help: code=%d count=%d want 0 / 1", code, cnt)
	}
	if code, cnt := measure("Runner.Run doctor --help", false, []string{"doctor", "--help"}); code != 0 || cnt != 1 {
		t.Fatalf("Runner.Run positive control doctor --help: code=%d count=%d want 0 / 1", code, cnt)
	}

	// Hot-path and exact 1-arg version commands must construct ZERO Cobra trees on both entry points.
	zeroCases := []struct {
		name     string
		args     []string
		wantCode int
	}{
		{"render_single_dash_host", []string{"render", "-host", "pi"}, 0},
		{"hook", []string{"hook", "--host", "claude", "--event", "Stop"}, 0},
		{"daemon", []string{"daemon", "--idle-timeout", "invalid"}, 2},
		{"mcp", []string{"mcp", "--unknown-flag"}, 2},
		{"short_v", []string{"-v"}, 0},
		{"long_version", []string{"--version"}, 0},
		{"subcmd_version", []string{"version"}, 0},
	}

	for _, tc := range zeroCases {
		if code, cnt := measure("cli.Run "+tc.name, true, tc.args); code != tc.wantCode || cnt != 0 {
			t.Fatalf("cli.Run %s (%v): code=%d (want %d) cobraBuildCount=%d (want 0)", tc.name, tc.args, code, tc.wantCode, cnt)
		}
		if code, cnt := measure("Runner.Run "+tc.name, false, tc.args); code != tc.wantCode || cnt != 0 {
			t.Fatalf("Runner.Run %s (%v): code=%d (want %d) cobraBuildCount=%d (want 0)", tc.name, tc.args, code, tc.wantCode, cnt)
		}
	}
}

func TestCobraStrictHelpValueDirectParserBypassingPreflight(t *testing.T) {
	tr, _ := i18n.NewEmbedTranslator("")
	runner := NewRunner(Deps{Translator: tr})
	findReset := func() *cobra.Command {
		cfg := &cobraRunConfig{
			Ctx:    context.Background(),
			Stdout: io.Discard,
			Stderr: io.Discard,
			Locale: "en",
			Tr:     tr,
		}
		root := newRootCmd(runner, cfg)
		cmd, _, err := root.Find([]string{"config", "reset"})
		if err != nil || cmd == nil || cmd.Name() != "reset" {
			t.Fatalf("failed to locate config reset: cmd=%v err=%v", cmd, err)
		}
		return cmd
	}

	// 1. --help followed by --help=false must error AND preserve latched true.
	c1 := findReset()
	if err := c1.ParseFlags([]string{"--help", "--help=false"}); err == nil {
		t.Fatalf("expected error on --help --help=false")
	}
	if v, err := c1.Flags().GetBool("help"); err != nil || !v {
		t.Fatalf("expected latched help=true after rejected --help=false, got v=%v err=%v", v, err)
	}

	// 2. Grouped short -hh=false must error AND preserve latched true.
	c2 := findReset()
	if err := c2.ParseFlags([]string{"-hh=false"}); err == nil {
		t.Fatalf("expected error on -hh=false")
	}
	if v, err := c2.Flags().GetBool("help"); err != nil || !v {
		t.Fatalf("expected latched help=true after rejected -hh=false, got v=%v err=%v", v, err)
	}

	// 3. Initial --help=0 must error AND keep default false unchanged.
	c3 := findReset()
	if err := c3.ParseFlags([]string{"--help=0"}); err == nil {
		t.Fatalf("expected error on --help=0")
	}
	if v, err := c3.Flags().GetBool("help"); err != nil || v {
		t.Fatalf("expected help=false unchanged after rejected --help=0, got v=%v err=%v", v, err)
	}

	// 4. Malformed value must error.
	c4 := findReset()
	if err := c4.ParseFlags([]string{"--help=notabool"}); err == nil {
		t.Fatalf("expected error on --help=notabool")
	}

	// 5. Valid -h succeeds and GetBool("help") returns true.
	c5 := findReset()
	if err := c5.ParseFlags([]string{"-h"}); err != nil {
		t.Fatalf("expected -h to parse cleanly, got %v", err)
	}
	if v, err := c5.Flags().GetBool("help"); err != nil || !v {
		t.Fatalf("expected help=true after -h, got v=%v err=%v", v, err)
	}
}

func TestCobraHelpFlagCompletenessAllCommandsFiveLocales(t *testing.T) {
	tr, err := i18n.NewEmbedTranslator("")
	if err != nil {
		t.Fatalf("NewEmbedTranslator: %v", err)
	}
	runner := NewRunner(Deps{Translator: tr})
	locales := []string{"en", "zh-CN", "zh-TW", "ja", "ko"}

	for _, loc := range locales {
		t.Run("locale_"+loc, func(t *testing.T) {
			var buf bytes.Buffer
			cfg := &cobraRunConfig{
				Ctx:    context.Background(),
				Stdout: &buf,
				Stderr: io.Discard,
				Env:    map[string]string{"NO_COLOR": "1"},
				Locale: loc,
				Tr:     tr,
			}
			root := newRootCmd(runner, cfg)

			var walk func(cmd *cobra.Command)
			walk = func(cmd *cobra.Command) {
				if cmd.Hidden {
					return
				}
				buf.Reset()
				if err := cmd.Help(); err != nil {
					t.Fatalf("[%s] %s Help() failed: %v", loc, cmd.CommandPath(), err)
				}
				rendered := buf.String()

				// Every command must have -h/--help with localized non-empty usage.
				hf := cmd.Flags().Lookup("help")
				if hf == nil || hf.Shorthand != "h" {
					t.Fatalf("[%s] %s missing -h/--help flag", loc, cmd.CommandPath())
				}
				// Every subcommand must inherit --verbose.
				if cmd != root {
					vf := cmd.InheritedFlags().Lookup("verbose")
					if vf == nil {
						t.Fatalf("[%s] %s missing inherited --verbose flag", loc, cmd.CommandPath())
					}
				}

				checkFlagSet := func(kind string, fs *pflag.FlagSet) {
					fs.VisitAll(func(f *pflag.Flag) {
						if f.Hidden {
							return
						}
						if strings.TrimSpace(f.Usage) == "" {
							t.Fatalf("[%s] %s %s flag --%s has empty usage", loc, cmd.CommandPath(), kind, f.Name)
						}
						if strings.Contains(f.Usage, "cli.flag.") || strings.Contains(f.Usage, "cli.help.") {
							t.Fatalf("[%s] %s %s flag --%s has raw i18n key %q", loc, cmd.CommandPath(), kind, f.Name, f.Usage)
						}
						if !strings.Contains(rendered, "--"+f.Name) {
							t.Fatalf("[%s] %s rendered help missing %s flag --%s:\n%s", loc, cmd.CommandPath(), kind, f.Name, rendered)
						}
						if f.Shorthand != "" && !strings.Contains(rendered, "-"+f.Shorthand) {
							t.Fatalf("[%s] %s rendered help missing shorthand -%s for --%s:\n%s", loc, cmd.CommandPath(), f.Shorthand, f.Name, rendered)
						}
						if !strings.Contains(rendered, f.Usage) {
							t.Fatalf("[%s] %s rendered help missing usage %q for --%s:\n%s", loc, cmd.CommandPath(), f.Usage, f.Name, rendered)
						}
					})
				}

				checkFlagSet("local", cmd.NonInheritedFlags())
				checkFlagSet("inherited", cmd.InheritedFlags())

				for _, sub := range cmd.Commands() {
					walk(sub)
				}
			}

			walk(root)
		})
	}
}

func TestReviewFixConfigGetAcceptsProjectFlag(t *testing.T) {
	ctx := context.Background()
	tr, _ := i18n.NewEmbedTranslator("")
	env := map[string]string{"AGENT_HUD_LOCALE": "en"}
	cfgStub := &stubConfigAll{getVal: "compact"}
	r := NewRunner(Deps{Config: cfgStub, Translator: tr})

	for _, args := range [][]string{
		{"config", "get", "--project", "preset"},
		{"config", "get", "preset", "--project"},
		{"config", "get", "-project", "preset"},
		{"config", "get", "preset", "-project"},
	} {
		var out, errBuf bytes.Buffer
		code := r.Run(ctx, args, nil, &out, &errBuf, env)
		if code != 0 || strings.TrimSpace(out.String()) != "compact" || errBuf.Len() != 0 {
			t.Fatalf("args=%v: exit=%d out=%q err=%q, want exit=0 out=\"compact\"", args, code, out.String(), errBuf.String())
		}
	}
}
