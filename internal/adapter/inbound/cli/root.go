package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/charmbracelet/x/term"

	"github.com/FlameMida/agent-hud/internal/adapter/inbound/daemon"
	"github.com/FlameMida/agent-hud/internal/adapter/inbound/mcp"
	"github.com/FlameMida/agent-hud/internal/adapter/inbound/tui"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/collector/custom"
	gitcol "github.com/FlameMida/agent-hud/internal/adapter/outbound/collector/git"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/collector/sysmem"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/collector/transcript"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/collector/workspace"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/emitter/ansi"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/emitter/uitree"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/host/agy"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/host/claude"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/host/codex"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/host/copilot"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/host/cursor"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/host/grok"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/host/kimi"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/host/pi"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/host/qwen"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/i18n"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/cache"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/jsonc"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/paths"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/settings"
	"github.com/FlameMida/agent-hud/internal/app"
	"github.com/FlameMida/agent-hud/internal/domain/layout"
	"github.com/FlameMida/agent-hud/internal/port"
)

const (
	stdinFirstByteTimeout = 250 * time.Millisecond
	stdinTotalTimeout     = 350 * time.Millisecond
	renderTotalTimeout    = 850 * time.Millisecond
	maxStdinBytes         = 4 << 20 // 4 MiB
	gitCmdTimeout         = 200 * time.Millisecond
	quotaSnapshotTTL      = 5 * time.Minute
)

// Version is overridden at build time via -ldflags.
var Version = "1.0.0"

// Deps holds explicitly injected use cases for the CLI inbound adapter.
type Deps struct {
	Render      port.RenderUseCase
	Preview     port.PreviewUseCase
	Config      port.ConfigUseCase
	Doctor      port.DoctorUseCase
	Wire        port.WireUseCase
	Inspect     port.InspectUseCase
	Translator  port.Translator
	ConfigStore port.ConfigStore
	Ledger      port.LedgerStore
	IsTTY       func(in io.Reader, out io.Writer) bool
	RunStudio   func(ctx context.Context, deps tui.Deps, opts tui.StudioOptions, in io.Reader, out io.Writer) (bool, error)
	RunWizard   func(ctx context.Context, deps tui.Deps, opts tui.WizardOptions, in io.Reader, out io.Writer) (tui.WizardResult, error)
	RunInspect  func(ctx context.Context, deps tui.Deps, opts tui.InspectOptions, in io.Reader, out io.Writer) error
}

// Runner dispatches agent-hud CLI subcommands.
type Runner struct {
	deps Deps
}

// NewRunner constructs a CLI runner with injected use cases.
func NewRunner(deps Deps) *Runner {
	return &Runner{deps: deps}
}

// NewDefaultRunner constructs the full hexagonal dependency graph from env (shared by main and tests).
func NewDefaultRunner(env map[string]string) *Runner {
	hosts := allHostNormalizers()
	cfgDir := paths.ConfigDir(env)
	cacheDir := paths.CacheDir(env)
	binPath := paths.StableBinaryPath(env)

	emitter := ansi.NewEmitter()
	uiEmitter := uitree.NewEmitter()
	tr, _ := i18n.NewEmbedTranslator(filepath.Join(cfgDir, "locales"))
	cfgStore := jsonc.NewStore(cfgDir)
	settingsStore := settings.NewJSONSettingsStore(settings.WithEnv(env))
	fileCache := cache.NewFileCache(cacheDir)
	ledger := cache.NewCostLedger(cacheDir)
	quotaSnap := cache.NewQuotaSnapshotStore(cacheDir, quotaSnapshotTTL)
	sessionSnap := cache.NewSessionSnapshotStore(cacheDir)
	builder := layout.NewBuilder(tr)

	collectors := []port.Collector{
		gitcol.NewCollector(fileCache, gitCmdTimeout),
		transcript.NewCollector(fileCache),
		workspace.NewCollector(fileCache),
		sysmem.NewCollector(fileCache),
	}

	renderSvc := app.NewRenderService(hosts, cfgStore, collectors, ledger, quotaSnap, builder, emitter, tr)
	renderSvc.SetCustomSegmentRunner(custom.NewRunner(fileCache))
	renderSvc.SetNamedEmitter("uitree", uiEmitter)
	renderSvc.SetSessionSnapshotStore(sessionSnap)
	previewSvc := app.NewPreviewService(cfgStore, builder, emitter, tr)
	previewSvc.SetNamedEmitter("uitree", uiEmitter)
	configSvc := app.NewConfigService(cfgStore)
	doctorSvc := app.NewDoctorService(Version, cfgStore, renderSvc, settingsStore)
	doctorSvc.SetDaemonProber(daemonProberFunc(func(ctx context.Context) (port.DaemonCheck, error) {
		return daemon.Probe(ctx, paths.RuntimeSocketPath(env), 150*time.Millisecond)
	}))
	wireSvc := app.NewWireService(settingsStore, binPath)
	inspectSvc := app.NewInspectService(sessionSnap, collectors, ledger, quotaSnap)

	return NewRunner(Deps{
		Render:      renderSvc,
		Preview:     previewSvc,
		Config:      configSvc,
		Doctor:      doctorSvc,
		Wire:        wireSvc,
		Inspect:     inspectSvc,
		Translator:  tr,
		ConfigStore: cfgStore,
		Ledger:      ledger,
		IsTTY:       isInteractiveTTY,
		RunStudio:   tui.RunStudio,
		RunWizard:   tui.RunWizard,
		RunInspect:  tui.RunInspect,
	})
}

// newFastRenderRunner constructs only the minimal dependency graph needed for hot-path
// `render`, `daemon`, and `mcp` commands (skipping preview/config/doctor/wire/inspect/settings).
// hostNormalizers maps every supported host ID to its normalizer constructor.
var hostNormalizers = map[string]func() port.HostNormalizer{
	"claude":  func() port.HostNormalizer { return claude.NewNormalizer() },
	"agy":     func() port.HostNormalizer { return agy.NewNormalizer() },
	"pi":      func() port.HostNormalizer { return pi.NewNormalizer() },
	"codex":   func() port.HostNormalizer { return codex.NewNormalizer() },
	"kimi":    func() port.HostNormalizer { return kimi.NewNormalizer() },
	"qwen":    func() port.HostNormalizer { return qwen.NewNormalizer() },
	"cursor":  func() port.HostNormalizer { return cursor.NewNormalizer() },
	"grok":    func() port.HostNormalizer { return grok.NewNormalizer() },
	"copilot": func() port.HostNormalizer { return copilot.NewNormalizer() },
}

// allHostNormalizers instantiates every registered host normalizer.
func allHostNormalizers() map[string]port.HostNormalizer {
	hosts := make(map[string]port.HostNormalizer, len(hostNormalizers))
	for id, mk := range hostNormalizers {
		hosts[id] = mk()
	}
	return hosts
}

// hostFlagChoices is the (a|b|c) enumeration shown in --help for --host flags.
var hostFlagChoices = strings.Join([]string{"claude", "agy", "pi", "codex", "kimi", "qwen", "cursor", "grok", "copilot"}, "|")

// hostFlagUsage returns the flag description for a --host flag.
func hostFlagUsage(prefix string) string {
	return prefix + " (" + hostFlagChoices + ")"
}

func newFastRenderRunner(env map[string]string, singleHost string) *Runner {
	hosts := make(map[string]port.HostNormalizer, len(hostNormalizers))
	single := strings.ToLower(strings.TrimSpace(singleHost))
	if mk, ok := hostNormalizers[single]; ok {
		hosts[single] = mk()
	} else {
		hosts = allHostNormalizers()
	}

	cfgDir := paths.ConfigDir(env)
	cacheDir := paths.CacheDir(env)

	emitter := ansi.NewEmitter()
	uiEmitter := uitree.NewEmitter()
	tr, _ := i18n.NewEmbedTranslator(filepath.Join(cfgDir, "locales"))
	cfgStore := jsonc.NewStore(cfgDir)
	fileCache := cache.NewFileCache(cacheDir)
	ledger := cache.NewCostLedger(cacheDir)
	quotaSnap := cache.NewQuotaSnapshotStore(cacheDir, quotaSnapshotTTL)
	sessionSnap := cache.NewSessionSnapshotStore(cacheDir)
	builder := layout.NewBuilder(tr)

	collectors := []port.Collector{
		gitcol.NewCollector(fileCache, gitCmdTimeout),
		transcript.NewCollector(fileCache),
		workspace.NewCollector(fileCache),
		sysmem.NewCollector(fileCache),
	}

	renderSvc := app.NewRenderService(hosts, cfgStore, collectors, ledger, quotaSnap, builder, emitter, tr)
	renderSvc.SetCustomSegmentRunner(custom.NewRunner(fileCache))
	renderSvc.SetNamedEmitter("uitree", uiEmitter)
	renderSvc.SetSessionSnapshotStore(sessionSnap)

	return NewRunner(Deps{
		Render:      renderSvc,
		Translator:  tr,
		ConfigStore: cfgStore,
		Ledger:      ledger,
	})
}

// renderFlags is the flag set runRender parses. extractHostFlag parses the
// same definition, so the fast runner's pre-parse cannot drift from the real
// one: both stop at the first non-flag argument, at `--`, and at the first
// unknown flag, exactly as flag.Parse does, and both let the last parsed
// occurrence win.
type renderFlags struct {
	fs     *flag.FlagSet
	host   *string
	width  *int
	config *string
	locale *string
	format *string
}

func newRenderFlags() *renderFlags {
	fs := flag.NewFlagSet("render", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	return &renderFlags{
		fs:     fs,
		host:   fs.String("host", "claude", hostFlagUsage("host identifier")),
		width:  fs.Int("width", 0, "override terminal width"),
		config: fs.String("config", "", "override config path"),
		locale: fs.String("locale", "", "override locale"),
		format: fs.String("format", "", "output format (ansi|uitree)"),
	}
}

// extractHostFlag resolves the render command's --host the way runRender will,
// so that the fast runner preloads the same single normalizer the command will
// look up. It returns "" for a value that names no registered host so the
// caller falls back to the full normalizer set instead of guessing wrong. No
// --host at all means the flag default, "claude".
func extractHostFlag(args []string) string {
	rf := newRenderFlags()
	_ = rf.fs.Parse(args)
	host := strings.ToLower(strings.TrimSpace(*rf.host))
	if _, ok := hostNormalizers[host]; ok {
		return host
	}
	return ""
}

// Run executes the CLI command with default dependencies constructed from env.
func Run(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer, env map[string]string) int {
	if len(args) > 0 {
		switch args[0] {
		case "--version", "-v", "version":
			_, _ = fmt.Fprintf(stdout, "agent-hud %s\n", Version)
			return 0
		case "render":
			return newFastRenderRunner(env, extractHostFlag(args[1:])).Run(ctx, args, stdin, stdout, stderr, env)
		case "daemon":
			return newFastRenderRunner(env, "").Run(ctx, args, stdin, stdout, stderr, env)
		case "mcp":
			return newFastRenderRunner(env, "codex").Run(ctx, args, stdin, stdout, stderr, env)
		}
	}
	return NewDefaultRunner(env).Run(ctx, args, stdin, stdout, stderr, env)
}

// Run executes the parsed command against the configured use cases.
func (r *Runner) Run(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer, env map[string]string) int {
	if len(args) == 0 {
		_, _ = fmt.Fprintln(stderr, "usage: agent-hud <render|preview|setup|config|inspect|-p|wire|unwire|doctor|daemon|mcp> [flags]")
		return 2
	}

	switch args[0] {
	case "--version", "-v", "version":
		_, _ = fmt.Fprintf(stdout, "agent-hud %s\n", Version)
		return 0
	case "render":
		return r.runRender(ctx, args[1:], stdin, stdout, env)
	case "preview":
		return r.runPreview(ctx, args[1:], stdout, stderr, env)
	case "setup":
		return r.runSetup(ctx, args[1:], stdin, stdout, stderr, env)
	case "config":
		return r.runConfig(ctx, args[1:], stdin, stdout, stderr, env)
	case "inspect", "-p":
		return r.runInspect(ctx, args[1:], stdin, stdout, stderr, env)
	case "doctor":
		return r.runDoctor(ctx, args[1:], stdout, stderr, env)
	case "wire":
		return r.runWire(ctx, args[1:], stdout, stderr, env)
	case "unwire":
		return r.runUnwire(ctx, args[1:], stdout, stderr, env)
	case "daemon":
		return r.runDaemon(ctx, args[1:], stderr, env)
	case "mcp":
		return r.runMCP(ctx, args[1:], stdin, stdout, stderr, env)
	default:
		_, _ = fmt.Fprintf(stderr, "unknown command: %s\n", args[0])
		return 2
	}
}

func (r *Runner) runRender(ctx context.Context, args []string, stdin io.Reader, stdout io.Writer, env map[string]string) (exitCode int) {
	// Hard contract: render MUST always return exit code 0 within bounded time even on panic or stalled stdin.
	defer func() {
		_ = recover()
		exitCode = 0
	}()

	renderCtx, cancel := context.WithTimeout(ctx, renderTotalTimeout)
	defer cancel()

	rf := newRenderFlags()
	_ = rf.fs.Parse(args)

	rawStdin := readStdinBounded(renderCtx, stdin, stdinFirstByteTimeout, stdinTotalTimeout, maxStdinBytes)
	cwd := ""
	effEnv := env
	if *rf.locale != "" {
		effEnv = make(map[string]string, len(env)+1)
		for k, v := range env {
			effEnv[k] = v
		}
		effEnv["AGENT_HUD_LOCALE"] = *rf.locale
	}
	if effEnv != nil {
		cwd = effEnv["PWD"]
	}

	if r.deps.Render == nil {
		return 0
	}
	out, err := r.deps.Render.Render(renderCtx, port.RenderRequest{
		HostID:        *rf.host,
		RawStdin:      rawStdin,
		Env:           effEnv,
		WidthOverride: *rf.width,
		ConfigPath:    *rf.config,
		CWD:           cwd,
		Format:        *rf.format,
	})
	if err == nil && len(out) > 0 && stdout != nil {
		_, _ = stdout.Write(out)
	}
	return 0
}

func (r *Runner) runPreview(ctx context.Context, args []string, stdout, stderr io.Writer, env map[string]string) int {
	fs := flag.NewFlagSet("preview", flag.ContinueOnError)
	fs.SetOutput(stderr)
	host := fs.String("host", "claude", hostFlagUsage("host identifier"))
	width := fs.Int("width", 120, "preview width in columns")
	preset := fs.String("preset", "", "override preset name (full|compact|minimal|zen)")
	locale := fs.String("locale", "", "override locale")
	hudLocale := fs.String("hud-locale", "", "override HUD short-label locale")
	icons := fs.String("icons", "", "override icon set (nerd|unicode|ascii)")
	format := fs.String("format", "ansi", "output format (ansi|uitree)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() > 0 {
		_, _ = fmt.Fprintf(stderr, "unexpected arguments: %v\n", fs.Args())
		return 2
	}
	if r.deps.Preview == nil {
		_, _ = fmt.Fprintln(stderr, "preview service unavailable")
		return 1
	}

	cwd := ""
	if env != nil {
		cwd = env["PWD"]
	}
	out, err := r.deps.Preview.Preview(ctx, port.PreviewRequest{
		HostID:    *host,
		Width:     *width,
		Preset:    *preset,
		Locale:    *locale,
		HUDLocale: *hudLocale,
		Icons:     *icons,
		Format:    *format,
		CWD:       cwd,
		Env:       env,
	})
	if err != nil {
		_, _ = fmt.Fprintln(stderr, err.Error())
		return 2
	}
	if len(out) > 0 && stdout != nil {
		_, _ = stdout.Write(out)
	}
	return 0
}

func (r *Runner) tuiDeps() tui.Deps {
	return tui.Deps{
		Config:     r.deps.Config,
		Preview:    r.deps.Preview,
		Doctor:     r.deps.Doctor,
		Wire:       r.deps.Wire,
		Inspect:    r.deps.Inspect,
		Translator: r.deps.Translator,
	}
}

func (r *Runner) checkTTY(in io.Reader, out io.Writer) bool {
	if r.deps.IsTTY != nil {
		return r.deps.IsTTY(in, out)
	}
	return isInteractiveTTY(in, out)
}

func isInteractiveTTY(in io.Reader, out io.Writer) bool {
	inFile, okIn := in.(*os.File)
	outFile, okOut := out.(*os.File)
	if !okIn || !okOut || inFile == nil || outFile == nil {
		return false
	}
	return term.IsTerminal(inFile.Fd()) && term.IsTerminal(outFile.Fd())
}

func (r *Runner) launchWizard(ctx context.Context, cwd string, stdin io.Reader, stdout, stderr io.Writer, env map[string]string) int {
	if r.deps.Config != nil {
		if _, err := r.deps.Config.LoadEditable(cwd, false); err != nil {
			_, _ = fmt.Fprintf(stderr, "config file is corrupted (%v); fix the JSONC syntax or run 'agent-hud config reset' before running setup wizard.\n", err)
			return 2
		}
	}
	wizFn := r.deps.RunWizard
	if wizFn == nil {
		wizFn = tui.RunWizard
	}
	res, err := wizFn(ctx, r.tuiDeps(), tui.WizardOptions{
		CWD:           cwd,
		Locale:        r.resolveConfiguredLocale(cwd, env),
		BackupDir:     filepath.Join(paths.DataDir(env), "backups"),
		Env:           env,
		ReducedMotion: tui.IsReducedMotion(env),
	}, stdin, stdout)
	if err != nil {
		_, _ = fmt.Fprintln(stderr, err.Error())
		return 1
	}
	if res.OpenStudio {
		return r.launchStudio(ctx, cwd, false, stdin, stdout, stderr, env)
	}
	return 0
}

func (r *Runner) launchStudio(ctx context.Context, cwd string, project bool, stdin io.Reader, stdout, stderr io.Writer, env map[string]string) int {
	stuFn := r.deps.RunStudio
	if stuFn == nil {
		stuFn = tui.RunStudio
	}
	openWizard, err := stuFn(ctx, r.tuiDeps(), tui.StudioOptions{
		CWD:           cwd,
		Project:       project,
		Env:           env,
		ReducedMotion: tui.IsReducedMotion(env),
	}, stdin, stdout)
	if err != nil {
		_, _ = fmt.Fprintln(stderr, err.Error())
		return 1
	}
	if openWizard {
		return r.launchWizard(ctx, cwd, stdin, stdout, stderr, env)
	}
	return 0
}

func (r *Runner) runSetup(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer, env map[string]string) int {
	fs := flag.NewFlagSet("setup", flag.ContinueOnError)
	fs.SetOutput(stderr)
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() > 0 {
		_, _ = fmt.Fprintf(stderr, "unexpected arguments: %v\n", fs.Args())
		return 2
	}
	if !r.checkTTY(stdin, stdout) {
		_, _ = fmt.Fprintln(stderr, "agent-hud setup requires an interactive TTY; use 'agent-hud config set ...' and 'agent-hud wire --host <h>' in non-interactive environments.")
		return 2
	}
	cwd := ""
	if env != nil {
		cwd = env["PWD"]
	}
	return r.launchWizard(ctx, cwd, stdin, stdout, stderr, env)
}

func (r *Runner) runConfig(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer, env map[string]string) int {
	if r.deps.Config == nil {
		_, _ = fmt.Fprintln(stderr, "config service unavailable")
		return 1
	}
	cwd := ""
	if env != nil {
		cwd = env["PWD"]
	}

	// Interactive mode: `agent-hud config [--project] [--wizard]`
	if len(args) == 0 || strings.HasPrefix(args[0], "-") {
		project := false
		wizard := false
		for _, arg := range args {
			switch arg {
			case "--project", "-project":
				project = true
			case "--wizard", "-wizard":
				wizard = true
			default:
				_, _ = fmt.Fprintf(stderr, "unknown flag %q\nusage: agent-hud config [--project] [--wizard] | <get|set|unset|undo|reset|schema>\n", arg)
				return 2
			}
		}
		if project && wizard {
			_, _ = fmt.Fprintln(stderr, "error: --project and --wizard cannot be used together")
			return 2
		}
		if !r.checkTTY(stdin, stdout) {
			_, _ = fmt.Fprintln(stderr, "interactive 'agent-hud config' requires a TTY; use 'agent-hud config <get|set|unset|undo|reset|schema>' in scripts.")
			return 2
		}
		if wizard {
			return r.launchWizard(ctx, cwd, stdin, stdout, stderr, env)
		}
		ed, err := r.deps.Config.LoadEditable(cwd, project)
		if err != nil {
			_, _ = fmt.Fprintf(stderr, "config file is corrupted (%v); fix the JSONC syntax or run 'agent-hud config reset' before opening Config Studio.\n", err)
			return 2
		}
		if !project && !ed.Exists {
			return r.launchWizard(ctx, cwd, stdin, stdout, stderr, env)
		}
		return r.launchStudio(ctx, cwd, project, stdin, stdout, stderr, env)
	}

	sub := args[0]
	var rest []string
	project := false
	for _, arg := range args[1:] {
		if arg == "--project" || arg == "-project" {
			project = true
			continue
		}
		if strings.HasPrefix(arg, "-") {
			_, _ = fmt.Fprintf(stderr, "unknown flag %q\n", arg)
			return 2
		}
		rest = append(rest, arg)
	}

	switch sub {
	case "get":
		dotPath := ""
		if len(rest) > 1 {
			_, _ = fmt.Fprintln(stderr, "usage: agent-hud config get [path]")
			return 2
		}
		if len(rest) == 1 {
			dotPath = rest[0]
		}
		val, err := r.deps.Config.Get(cwd, dotPath)
		if err != nil {
			_, _ = fmt.Fprintln(stderr, err.Error())
			return 2
		}
		_, _ = fmt.Fprintln(stdout, val)
		return 0

	case "set":
		if err := r.deps.Config.Set(cwd, project, rest); err != nil {
			_, _ = fmt.Fprintln(stderr, err.Error())
			return 2
		}
		return 0

	case "unset":
		if err := r.deps.Config.Unset(cwd, project, rest); err != nil {
			_, _ = fmt.Fprintln(stderr, err.Error())
			return 2
		}
		return 0

	case "undo":
		if len(rest) > 0 {
			_, _ = fmt.Fprintln(stderr, "usage: agent-hud config undo [--project]")
			return 2
		}
		if err := r.deps.Config.Undo(cwd, project); err != nil {
			_, _ = fmt.Fprintln(stderr, err.Error())
			return 2
		}
		return 0

	case "reset":
		if len(rest) > 0 {
			_, _ = fmt.Fprintln(stderr, "usage: agent-hud config reset [--project]")
			return 2
		}
		if err := r.deps.Config.Reset(cwd, project); err != nil {
			_, _ = fmt.Fprintln(stderr, err.Error())
			return 2
		}
		return 0

	case "schema":
		data := r.deps.Config.Schema()
		if len(data) > 0 && stdout != nil {
			_, _ = stdout.Write(data)
		}
		return 0

	default:
		_, _ = fmt.Fprintf(stderr, "unknown config subcommand: %s\n", sub)
		return 2
	}
}

func (r *Runner) runInspect(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer, env map[string]string) int {
	if r.deps.Inspect == nil {
		_, _ = fmt.Fprintln(stderr, "inspect service unavailable")
		return 1
	}
	fs := flag.NewFlagSet("inspect", flag.ContinueOnError)
	fs.SetOutput(stderr)
	host := fs.String("host", "", hostFlagUsage("filter by host"))
	session := fs.String("session", "", "filter by session ID")
	listSessions := fs.Bool("sessions", false, "list recent cached sessions")
	asJSON := fs.Bool("json", false, "output structured JSON")
	asPlain := fs.Bool("plain", false, "output structured plain text without TUI")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() > 0 {
		_, _ = fmt.Fprintf(stderr, "unexpected arguments: %v\n", fs.Args())
		return 2
	}
	h := strings.ToLower(strings.TrimSpace(*host))
	if h != "" && !app.IsWireableHost(h) {
		_, _ = fmt.Fprintf(stderr, "invalid --host %q (expected %s)\n", *host, app.WireableHostList)
		return 2
	}

	cwd := ""
	if env != nil {
		cwd = env["PWD"]
	}

	if *listSessions {
		sessions, err := r.deps.Inspect.ListSessions(ctx)
		if err != nil {
			_, _ = fmt.Fprintln(stderr, err.Error())
			return 1
		}
		if *asJSON {
			if sessions == nil {
				sessions = []port.SessionSummary{}
			}
			enc, _ := json.MarshalIndent(sessions, "", "  ")
			_, _ = fmt.Fprintln(stdout, string(enc))
			return 0
		}
		if len(sessions) == 0 {
			_, _ = fmt.Fprintln(stdout, "no cached sessions")
			return 0
		}
		for _, s := range sessions {
			_, _ = fmt.Fprintf(stdout, "%s:%s\tmodel=%s\tage=%ds\tcwd=%s\n", s.HostID, s.SessionID, s.Model, s.AgeSec, s.CWD)
		}
		return 0
	}

	if *asJSON {
		rep, err := r.deps.Inspect.Inspect(ctx, port.InspectRequest{
			HostID:    h,
			SessionID: strings.TrimSpace(*session),
			CWD:       cwd,
			Env:       env,
		})
		if err != nil {
			_, _ = fmt.Fprintln(stderr, err.Error())
			return 1
		}
		enc, _ := json.MarshalIndent(rep, "", "  ")
		_, _ = fmt.Fprintln(stdout, string(enc))
		return 0
	}

	if *asPlain || !r.checkTTY(stdin, stdout) {
		rep, err := r.deps.Inspect.Inspect(ctx, port.InspectRequest{
			HostID:    h,
			SessionID: strings.TrimSpace(*session),
			CWD:       cwd,
			Env:       env,
		})
		if err != nil {
			_, _ = fmt.Fprintln(stderr, err.Error())
			return 1
		}
		loc := r.resolveConfiguredLocale(cwd, env)
		_, _ = fmt.Fprint(stdout, tui.FormatInspectPlain(rep, r.deps.Translator, loc))
		return 0
	}

	inspFn := r.deps.RunInspect
	if inspFn == nil {
		inspFn = tui.RunInspect
	}
	if err := inspFn(ctx, r.tuiDeps(), tui.InspectOptions{
		CWD:           cwd,
		Host:          h,
		SessionID:     strings.TrimSpace(*session),
		Locale:        r.resolveConfiguredLocale(cwd, env),
		Env:           env,
		ReducedMotion: tui.IsReducedMotion(env),
	}, stdin, stdout); err != nil {
		_, _ = fmt.Fprintln(stderr, err.Error())
		return 1
	}
	return 0
}

func (r *Runner) resolveConfiguredLocale(cwd string, env map[string]string) string {
	configured := "auto"
	if r.deps.ConfigStore != nil {
		if prof, _, err := r.deps.ConfigStore.LoadEffective(cwd, ""); err == nil && prof.Locale != "" {
			configured = prof.Locale
		}
	}
	if r.deps.Translator != nil {
		return r.deps.Translator.ResolveLocale(configured, env)
	}
	return "en"
}

func (r *Runner) runDoctor(ctx context.Context, args []string, stdout, stderr io.Writer, env map[string]string) int {
	if r.deps.Doctor == nil {
		_, _ = fmt.Fprintln(stderr, "doctor service unavailable")
		return 1
	}
	fs := flag.NewFlagSet("doctor", flag.ContinueOnError)
	fs.SetOutput(stderr)
	host := fs.String("host", "all", "host filter ("+hostFlagChoices+"|all)")
	asJSON := fs.Bool("json", false, "output report as JSON")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() > 0 {
		_, _ = fmt.Fprintf(stderr, "unexpected arguments: %v\n", fs.Args())
		return 2
	}

	cwd := ""
	if env != nil {
		cwd = env["PWD"]
	}

	report, err := r.deps.Doctor.Diagnose(ctx, *host, cwd)
	if err != nil {
		_, _ = fmt.Fprintln(stderr, err.Error())
		return 2
	}

	if *asJSON {
		enc, _ := json.MarshalIndent(report, "", "  ")
		_, _ = fmt.Fprintln(stdout, string(enc))
	} else {
		loc := r.resolveConfiguredLocale(cwd, env)
		title := "agent-hud doctor"
		summary := "All checks passed."
		if !report.OK {
			summary = "Issues found; review diagnostics below."
		}
		if r.deps.Translator != nil {
			title = r.deps.Translator.Text(loc, "doctor.title", nil)
			if report.OK {
				summary = r.deps.Translator.Text(loc, "doctor.ok", nil)
			} else {
				summary = r.deps.Translator.Text(loc, "doctor.issues_found", nil)
			}
		}
		_, _ = fmt.Fprintf(stdout, "%s (%s)\n", title, report.BinaryVersion)
		_, _ = fmt.Fprintf(stdout, "  config_valid: %v\n", report.ConfigValid)
		if report.ConfigError != "" {
			_, _ = fmt.Fprintf(stdout, "  config_error: %s\n", report.ConfigError)
		}
		_, _ = fmt.Fprintf(stdout, "  smoke_render: %v\n", report.SmokeRenderOK)
		for _, h := range report.Hosts {
			_, _ = fmt.Fprintf(stdout, "  host[%s]: wired=%v %s\n", h.Host, h.Wired, h.StatusMessage)
		}
		if report.Daemon != nil {
			d := report.Daemon
			if d.Running {
				_, _ = fmt.Fprintf(stdout, "  daemon: running=true pid=%d version=%s conns=%d socket=%s\n", d.PID, d.Version, d.ActiveConnections, d.SocketPath)
			} else {
				_, _ = fmt.Fprintf(stdout, "  daemon: running=false stale=%v socket=%s\n", d.StaleSocket, d.SocketPath)
			}
			if d.Warning != "" {
				_, _ = fmt.Fprintf(stdout, "  ! daemon warning: %s\n", d.Warning)
			}
		}
		for _, w := range report.SecurityWarnings {
			msg := fmt.Sprintf("security warning: blocked %s (%s)", w.BlockedKey, w.Reason)
			if r.deps.Translator != nil {
				msg = r.deps.Translator.Text(loc, "doctor.security_blocked", map[string]any{"Key": w.BlockedKey})
			}
			_, _ = fmt.Fprintf(stdout, "  ! %s\n", msg)
		}
		_, _ = fmt.Fprintln(stdout, summary)
	}

	if !report.OK {
		return 1
	}
	return 0
}

func (r *Runner) runWire(ctx context.Context, args []string, stdout, stderr io.Writer, env map[string]string) int {
	if r.deps.Wire == nil {
		_, _ = fmt.Fprintln(stderr, "wire service unavailable")
		return 1
	}
	fs := flag.NewFlagSet("wire", flag.ContinueOnError)
	fs.SetOutput(stderr)
	host := fs.String("host", "", hostFlagUsage("host identifier"))
	replace := fs.Bool("replace", false, "back up and replace an existing statusLine agent-hud does not manage")
	pkgDir := fs.String("package-dir", "", "local package path or source for pi wiring")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() > 0 || strings.TrimSpace(*host) == "" {
		_, _ = fmt.Fprintln(stderr, "usage: agent-hud wire --host <"+hostFlagChoices+"> [--package-dir <path>] [--replace]")
		return 2
	}

	cwd := ""
	if env != nil {
		cwd = env["PWD"]
	}

	res, err := r.deps.Wire.WireWithOptions(ctx, *host, port.WireOptions{
		Replace:    *replace,
		PackageDir: *pkgDir,
		CWD:        cwd,
	})
	if err != nil {
		if errors.Is(err, port.ErrForeignStatusLine) {
			if r.deps.Translator != nil {
				loc := r.resolveConfiguredLocale(cwd, env)
				_, _ = fmt.Fprintln(stderr, r.deps.Translator.Text(loc, "wire.conflict", map[string]any{"Host": *host}))
			} else {
				_, _ = fmt.Fprintln(stderr, err.Error())
			}
			return 3
		}
		_, _ = fmt.Fprintln(stderr, err.Error())
		return 2
	}

	_, _ = fmt.Fprintf(stdout, "wired %s (%s) -> %s\n", res.Host, res.SettingsPath, res.Command)
	// Kimi Code renders only the first stdout line of the status command, so a multi-row layout
	// silently loses every row after the first. Say so at the moment of wiring (on stderr, keeping
	// stdout a single machine-readable line) and point at the one-line override.
	if res.Host == "kimi" && r.deps.Translator != nil {
		loc := r.resolveConfiguredLocale(cwd, env)
		_, _ = fmt.Fprintln(stderr, r.deps.Translator.Text(loc, "wire.kimi_first_line", nil))
	}
	return 0
}

func (r *Runner) runUnwire(ctx context.Context, args []string, stdout, stderr io.Writer, _ map[string]string) int {
	if r.deps.Wire == nil {
		_, _ = fmt.Fprintln(stderr, "wire service unavailable")
		return 1
	}
	fs := flag.NewFlagSet("unwire", flag.ContinueOnError)
	fs.SetOutput(stderr)
	host := fs.String("host", "", hostFlagUsage("host identifier"))
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() > 0 || strings.TrimSpace(*host) == "" {
		_, _ = fmt.Fprintln(stderr, "usage: agent-hud unwire --host <"+hostFlagChoices+">")
		return 2
	}

	res, err := r.deps.Wire.Unwire(ctx, *host)
	if err != nil {
		if errors.Is(err, port.ErrForeignStatusLine) {
			_, _ = fmt.Fprintln(stderr, err.Error())
			return 3
		}
		_, _ = fmt.Fprintln(stderr, err.Error())
		return 2
	}
	switch {
	case res.RestoredBackup && res.RestoredCommand != "":
		_, _ = fmt.Fprintf(stdout, "unwired %s and restored previous statusLine: %s\n", res.Host, res.RestoredCommand)
	case res.RestoredBackup:
		// The previous status line was a setting, not a command (a preset, an explicit null,
		// `type = "disabled"`), so there is no command to name; say which file got it back.
		_, _ = fmt.Fprintf(stdout, "unwired %s and restored the previous statusLine setting in %s\n", res.Host, res.SettingsPath)
	default:
		_, _ = fmt.Fprintf(stdout, "unwired %s (%s)\n", res.Host, res.SettingsPath)
	}
	// agent-hud was removed, but a backup that could not be restored must not vanish silently:
	// the previous status line is gone and the user needs to know where the file was kept.
	if res.SkippedBackupReason != "" {
		_, _ = fmt.Fprintln(stderr, "warning: "+res.SkippedBackupReason)
	}
	return 0
}

func (r *Runner) runDaemon(ctx context.Context, args []string, stderr io.Writer, env map[string]string) int {
	defaultIdle := "15s"
	if env != nil && strings.TrimSpace(env["AGENT_HUD_DAEMON_IDLE_TIMEOUT"]) != "" {
		defaultIdle = strings.TrimSpace(env["AGENT_HUD_DAEMON_IDLE_TIMEOUT"])
	}

	fs := flag.NewFlagSet("daemon", flag.ContinueOnError)
	fs.SetOutput(stderr)
	sockPath := fs.String("socket", "", "IPC socket or Windows named pipe path")
	idleRaw := fs.String("idle-timeout", defaultIdle, "idle shutdown duration after last client disconnects (must be > 0)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() > 0 {
		_, _ = fmt.Fprintf(stderr, "unexpected arguments: %v\n", fs.Args())
		return 2
	}

	idleDur, err := time.ParseDuration(strings.TrimSpace(*idleRaw))
	if err != nil || idleDur <= 0 {
		_, _ = fmt.Fprintf(stderr, "invalid --idle-timeout %q (must be a positive duration like 15s)\n", *idleRaw)
		return 2
	}

	resolvedSock := strings.TrimSpace(*sockPath)
	if resolvedSock == "" {
		resolvedSock = paths.RuntimeSocketPath(env)
	}

	sigCtx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()

	srv := daemon.NewServer(daemon.ServerConfig{
		SocketPath:  resolvedSock,
		CacheDir:    paths.CacheDir(env),
		IdleTimeout: idleDur,
		Version:     Version,
		Render:      r.deps.Render,
		Ledger:      r.deps.Ledger,
		Env:         env,
	})
	if err := srv.Run(sigCtx); err != nil {
		_, _ = fmt.Fprintln(stderr, err.Error())
		return 1
	}
	return 0
}

func (r *Runner) runMCP(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer, env map[string]string) int {
	fs := flag.NewFlagSet("mcp", flag.ContinueOnError)
	fs.SetOutput(stderr)
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() > 0 {
		_, _ = fmt.Fprintf(stderr, "unexpected arguments: %v\n", fs.Args())
		return 2
	}

	sigCtx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()

	srv := mcp.NewServer(mcp.Options{
		Version: Version,
		Render:  r.deps.Render,
		Ledger:  r.deps.Ledger,
		BaseEnv: env,
	})
	if err := srv.Serve(sigCtx, stdin, stdout); err != nil {
		_, _ = fmt.Fprintln(stderr, err.Error())
		return 1
	}
	return 0
}

type daemonProberFunc func(ctx context.Context) (port.DaemonCheck, error)

func (f daemonProberFunc) Probe(ctx context.Context) (port.DaemonCheck, error) {
	return f(ctx)
}

type readDeadliner interface {
	SetReadDeadline(t time.Time) error
}

// readStdinBounded enforces both a first-byte deadline and a total-read deadline
// so a stalled or half-closed stdin pipe can never hang render.
func readStdinBounded(ctx context.Context, stdin io.Reader, firstByteTimeout, totalTimeout time.Duration, maxBytes int64) []byte {
	if stdin == nil {
		return nil
	}
	if dl, ok := stdin.(readDeadliner); ok {
		_ = dl.SetReadDeadline(time.Now().Add(totalTimeout))
	}

	type chunk struct {
		data []byte
		err  error
	}
	ch := make(chan chunk, 4)
	go func() {
		defer close(ch)
		var total int64
		buf := make([]byte, 4096)
		for total < maxBytes {
			n, err := stdin.Read(buf)
			if n > 0 {
				remain := maxBytes - total
				if int64(n) > remain {
					n = int(remain)
				}
				cp := make([]byte, n)
				copy(cp, buf[:n])
				total += int64(n)
				select {
				case ch <- chunk{data: cp, err: err}:
				case <-ctx.Done():
					return
				}
			} else if err != nil {
				select {
				case ch <- chunk{err: err}:
				case <-ctx.Done():
				}
				return
			}
			if err != nil {
				return
			}
		}
	}()

	firstTimer := time.NewTimer(firstByteTimeout)
	defer firstTimer.Stop()
	totalTimer := time.NewTimer(totalTimeout)
	defer totalTimer.Stop()

	var out bytes.Buffer
	gotFirst := false
	for {
		if !gotFirst {
			select {
			case c, ok := <-ch:
				if !ok {
					return out.Bytes()
				}
				gotFirst = true
				if len(c.data) > 0 {
					out.Write(c.data)
				}
				if c.err != nil {
					return out.Bytes()
				}
			case <-firstTimer.C:
				return out.Bytes()
			case <-totalTimer.C:
				return out.Bytes()
			case <-ctx.Done():
				return out.Bytes()
			}
		} else {
			select {
			case c, ok := <-ch:
				if !ok {
					return out.Bytes()
				}
				if len(c.data) > 0 {
					out.Write(c.data)
				}
				if c.err != nil {
					return out.Bytes()
				}
			case <-totalTimer.C:
				return out.Bytes()
			case <-ctx.Done():
				return out.Bytes()
			}
		}
	}
}
