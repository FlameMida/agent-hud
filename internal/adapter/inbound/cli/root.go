package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/maverick/agent-hud/internal/adapter/outbound/collector/custom"
	gitcol "github.com/maverick/agent-hud/internal/adapter/outbound/collector/git"
	"github.com/maverick/agent-hud/internal/adapter/outbound/collector/sysmem"
	"github.com/maverick/agent-hud/internal/adapter/outbound/collector/transcript"
	"github.com/maverick/agent-hud/internal/adapter/outbound/collector/workspace"
	"github.com/maverick/agent-hud/internal/adapter/outbound/emitter/ansi"
	"github.com/maverick/agent-hud/internal/adapter/outbound/host/agy"
	"github.com/maverick/agent-hud/internal/adapter/outbound/host/claude"
	"github.com/maverick/agent-hud/internal/adapter/outbound/i18n"
	"github.com/maverick/agent-hud/internal/adapter/outbound/storage/cache"
	"github.com/maverick/agent-hud/internal/adapter/outbound/storage/jsonc"
	"github.com/maverick/agent-hud/internal/adapter/outbound/storage/settings"
	"github.com/maverick/agent-hud/internal/app"
	"github.com/maverick/agent-hud/internal/domain/config"
	"github.com/maverick/agent-hud/internal/domain/layout"
	"github.com/maverick/agent-hud/internal/port"
)

const (
	stdinFirstByteTimeout = 250 * time.Millisecond
	maxStdinBytes         = 4 << 20 // 4 MiB
	gitCmdTimeout         = 200 * time.Millisecond
	quotaSnapshotTTL      = 5 * time.Minute
)

// Version is overridden at build time via -ldflags.
var Version = "0.1.0-dev"

// Deps holds explicitly injected use cases for the CLI inbound adapter.
type Deps struct {
	Render     port.RenderUseCase
	Preview    port.PreviewUseCase
	Config     port.ConfigUseCase
	Doctor     port.DoctorUseCase
	Wire       port.WireUseCase
	Translator port.Translator
	ConfigDir  string
}

// Runner dispatches agent-hud CLI subcommands.
type Runner struct {
	deps Deps
}

// NewRunner constructs a CLI runner with injected use cases.
func NewRunner(deps Deps) *Runner {
	return &Runner{deps: deps}
}

// Run executes the CLI command with default dependencies constructed from env.
func Run(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer, env map[string]string) int {
	hosts := map[string]port.HostNormalizer{
		"claude": claude.NewNormalizer(),
		"agy":    agy.NewNormalizer(),
	}
	cfgDir := resolveConfigDir(env)
	cacheDir := resolveCacheDir(env)
	binPath := resolveStableBinaryPath(env)

	emitter := ansi.NewEmitter()
	tr, _ := i18n.NewEmbedTranslator(filepath.Join(cfgDir, "locales"))
	cfgStore := jsonc.NewStore(cfgDir)
	settingsStore := settings.NewJSONSettingsStore(settings.WithEnv(env))
	fileCache := cache.NewFileCache(cacheDir)
	ledger := cache.NewCostLedger(cacheDir)
	quotaSnap := cache.NewQuotaSnapshotStore(cacheDir, quotaSnapshotTTL)
	builder := layout.NewBuilder(tr)

	// Load ONLY global customSegments (never workspace .agent-hud.jsonc) for the custom collector.
	var globalCustom map[string]config.CustomSegmentSpec
	if globalProf, _, err := cfgStore.LoadEffective("", ""); err == nil {
		globalCustom = globalProf.CustomSegments
	}

	collectors := []port.Collector{
		gitcol.NewCollector(fileCache, gitCmdTimeout),
		transcript.NewCollector(fileCache),
		workspace.NewCollector(fileCache),
		sysmem.NewCollector(fileCache),
		custom.NewCollector(fileCache, globalCustom),
	}

	renderSvc := app.NewRenderService(hosts, cfgStore, collectors, ledger, quotaSnap, builder, emitter, tr)
	previewSvc := app.NewPreviewService(builder, emitter, tr)
	configSvc := app.NewConfigService(cfgStore)
	doctorSvc := app.NewDoctorService(Version, cfgStore, renderSvc, settingsStore)
	wireSvc := app.NewWireService(settingsStore, binPath)

	r := NewRunner(Deps{
		Render:     renderSvc,
		Preview:    previewSvc,
		Config:     configSvc,
		Doctor:     doctorSvc,
		Wire:       wireSvc,
		Translator: tr,
		ConfigDir:  cfgDir,
	})
	return r.Run(ctx, args, stdin, stdout, stderr, env)
}

func resolveStableBinaryPath(env map[string]string) string {
	binName := "agent-hud"
	if runtime.GOOS == "windows" {
		binName = "agent-hud.exe"
	}
	if env != nil {
		if xdg := env["XDG_DATA_HOME"]; xdg != "" {
			return filepath.Join(xdg, "agent-hud", "bin", binName)
		}
		if runtime.GOOS == "windows" && env["LOCALAPPDATA"] != "" {
			return filepath.Join(env["LOCALAPPDATA"], "agent-hud", "data", "bin", binName)
		}
		if home := env["HOME"]; home != "" {
			return filepath.Join(home, ".local", "share", "agent-hud", "bin", binName)
		}
	}
	return binName
}

func resolveConfigDir(env map[string]string) string {
	if env != nil {
		if xdg := env["XDG_CONFIG_HOME"]; xdg != "" {
			return filepath.Join(xdg, "agent-hud")
		}
		if home := env["HOME"]; home != "" {
			return filepath.Join(home, ".config", "agent-hud")
		}
	}
	return ""
}

func resolveCacheDir(env map[string]string) string {
	if env != nil {
		if xdg := env["XDG_CACHE_HOME"]; xdg != "" {
			return filepath.Join(xdg, "agent-hud")
		}
		if home := env["HOME"]; home != "" {
			return filepath.Join(home, ".cache", "agent-hud")
		}
	}
	return ""
}

// Run executes the parsed command against the configured use cases.
func (r *Runner) Run(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer, env map[string]string) int {
	if len(args) == 0 {
		_, _ = fmt.Fprintln(stderr, "usage: agent-hud <render|preview|config|wire|unwire|doctor> [flags]")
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
	case "config":
		return r.runConfig(args[1:], stdout, stderr, env)
	case "doctor":
		return r.runDoctor(ctx, args[1:], stdout, stderr, env)
	case "wire":
		return r.runWire(ctx, args[1:], stdout, stderr, env)
	case "unwire":
		return r.runUnwire(ctx, args[1:], stdout, stderr, env)
	default:
		_, _ = fmt.Fprintf(stderr, "unknown command: %s\n", args[0])
		return 2
	}
}

func (r *Runner) runRender(ctx context.Context, args []string, stdin io.Reader, stdout io.Writer, env map[string]string) (exitCode int) {
	// Hard contract: render MUST always return exit code 0 even on panic or malformed input.
	defer func() {
		_ = recover()
		exitCode = 0
	}()

	fs := flag.NewFlagSet("render", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	host := fs.String("host", "claude", "host identifier (claude|agy)")
	width := fs.Int("width", 0, "override terminal width")
	cfgPath := fs.String("config", "", "override config path")
	locale := fs.String("locale", "", "override locale")
	_ = fs.Parse(args)

	rawStdin := readStdinBounded(ctx, stdin, stdinFirstByteTimeout, maxStdinBytes)
	cwd := ""
	effEnv := env
	if *locale != "" {
		effEnv = make(map[string]string, len(env)+1)
		for k, v := range env {
			effEnv[k] = v
		}
		effEnv["AGENT_HUD_LOCALE"] = *locale
	}
	if effEnv != nil {
		cwd = effEnv["PWD"]
	}

	if r.deps.Render == nil {
		return 0
	}
	out, err := r.deps.Render.Render(ctx, port.RenderRequest{
		HostID:        *host,
		RawStdin:      rawStdin,
		Env:           effEnv,
		WidthOverride: *width,
		ConfigPath:    *cfgPath,
		CWD:           cwd,
	})
	if err == nil && len(out) > 0 && stdout != nil {
		_, _ = stdout.Write(out)
	}
	return 0
}

func (r *Runner) runPreview(ctx context.Context, args []string, stdout, stderr io.Writer, env map[string]string) int {
	fs := flag.NewFlagSet("preview", flag.ContinueOnError)
	fs.SetOutput(stderr)
	host := fs.String("host", "claude", "host identifier (claude|agy)")
	width := fs.Int("width", 120, "preview width in columns")
	preset := fs.String("preset", "full", "preset name (full|compact|minimal|zen)")
	locale := fs.String("locale", "", "override locale")
	hudLocale := fs.String("hud-locale", "", "override HUD short-label locale")
	icons := fs.String("icons", "", "override icon set (nerd|unicode|ascii)")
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

	out, err := r.deps.Preview.Preview(ctx, port.PreviewRequest{
		HostID:    *host,
		Width:     *width,
		Preset:    *preset,
		Locale:    *locale,
		HUDLocale: *hudLocale,
		Icons:     *icons,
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

func (r *Runner) runConfig(args []string, stdout, stderr io.Writer, env map[string]string) int {
	if r.deps.Config == nil {
		_, _ = fmt.Fprintln(stderr, "config service unavailable")
		return 1
	}
	if len(args) == 0 {
		_, _ = fmt.Fprintln(stderr, "usage: agent-hud config <get|set|unset|undo|reset|schema> [--project] [args...]")
		return 2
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

	cwd := ""
	if env != nil {
		cwd = env["PWD"]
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

func (r *Runner) runDoctor(ctx context.Context, args []string, stdout, stderr io.Writer, env map[string]string) int {
	if r.deps.Doctor == nil {
		_, _ = fmt.Fprintln(stderr, "doctor service unavailable")
		return 1
	}
	fs := flag.NewFlagSet("doctor", flag.ContinueOnError)
	fs.SetOutput(stderr)
	host := fs.String("host", "all", "host filter (claude|agy|all)")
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
		loc := "en"
		if r.deps.Translator != nil {
			loc = r.deps.Translator.ResolveLocale("auto", env)
		}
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
	host := fs.String("host", "", "host identifier (claude|agy)")
	replace := fs.Bool("replace", false, "back up and replace existing third-party statusLine")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() > 0 || strings.TrimSpace(*host) == "" {
		_, _ = fmt.Fprintln(stderr, "usage: agent-hud wire --host <claude|agy> [--replace]")
		return 2
	}

	res, err := r.deps.Wire.Wire(ctx, *host, *replace)
	if err != nil {
		if errors.Is(err, port.ErrForeignStatusLine) {
			loc := "en"
			if r.deps.Translator != nil {
				loc = r.deps.Translator.ResolveLocale("auto", env)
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
	return 0
}

func (r *Runner) runUnwire(ctx context.Context, args []string, stdout, stderr io.Writer, _ map[string]string) int {
	if r.deps.Wire == nil {
		_, _ = fmt.Fprintln(stderr, "wire service unavailable")
		return 1
	}
	fs := flag.NewFlagSet("unwire", flag.ContinueOnError)
	fs.SetOutput(stderr)
	host := fs.String("host", "", "host identifier (claude|agy)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() > 0 || strings.TrimSpace(*host) == "" {
		_, _ = fmt.Fprintln(stderr, "usage: agent-hud unwire --host <claude|agy>")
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
	if res.RestoredBackup {
		_, _ = fmt.Fprintf(stdout, "unwired %s and restored previous statusLine: %s\n", res.Host, res.RestoredCommand)
	} else {
		_, _ = fmt.Fprintf(stdout, "unwired %s (%s)\n", res.Host, res.SettingsPath)
	}
	return 0
}

func readStdinBounded(ctx context.Context, stdin io.Reader, firstByteTimeout time.Duration, maxBytes int64) []byte {
	if stdin == nil {
		return nil
	}

	type firstResult struct {
		buf []byte
		n   int
		err error
	}
	firstCh := make(chan firstResult, 1)
	go func() {
		b := make([]byte, 4096)
		n, err := stdin.Read(b)
		firstCh <- firstResult{buf: b[:n], n: n, err: err}
	}()

	timer := time.NewTimer(firstByteTimeout)
	defer timer.Stop()

	var first firstResult
	select {
	case first = <-firstCh:
	case <-timer.C:
		return nil
	case <-ctx.Done():
		return nil
	}

	var out bytes.Buffer
	if first.n > 0 {
		out.Write(first.buf)
	}
	if first.err != nil {
		return out.Bytes()
	}

	remaining := maxBytes - int64(out.Len())
	if remaining > 0 {
		_, _ = io.Copy(&out, io.LimitReader(stdin, remaining))
	}
	return out.Bytes()
}
