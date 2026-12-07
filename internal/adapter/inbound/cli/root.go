package cli

import (
	"bytes"
	"context"
	"flag"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"time"

	"github.com/maverick/agent-hud/internal/adapter/outbound/emitter/ansi"
	"github.com/maverick/agent-hud/internal/adapter/outbound/host/agy"
	"github.com/maverick/agent-hud/internal/adapter/outbound/host/claude"
	"github.com/maverick/agent-hud/internal/adapter/outbound/i18n"
	"github.com/maverick/agent-hud/internal/adapter/outbound/storage/jsonc"
	"github.com/maverick/agent-hud/internal/app"
	"github.com/maverick/agent-hud/internal/domain/layout"
	"github.com/maverick/agent-hud/internal/port"
)

const (
	stdinFirstByteTimeout = 250 * time.Millisecond
	maxStdinBytes         = 4 << 20 // 4 MiB
)

// Version is overridden at build time via -ldflags.
var Version = "0.1.0-dev"

// Deps holds explicitly injected use cases for the CLI inbound adapter.
type Deps struct {
	Render  port.RenderUseCase
	Preview port.PreviewUseCase
	Config  port.ConfigUseCase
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
	emitter := ansi.NewEmitter()
	cfgDir := resolveConfigDir(env)
	tr, _ := i18n.NewEmbedTranslator(filepath.Join(cfgDir, "locales"))
	cfgStore := jsonc.NewStore(cfgDir)
	builder := layout.NewBuilder(tr)
	r := NewRunner(Deps{
		Render:  app.NewRenderService(hosts, emitter),
		Preview: app.NewPreviewService(builder, emitter, tr),
		Config:  app.NewConfigService(cfgStore),
	})
	return r.Run(ctx, args, stdin, stdout, stderr, env)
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
	_ = fs.Parse(args)

	rawStdin := readStdinBounded(ctx, stdin, stdinFirstByteTimeout, maxStdinBytes)
	cwd := ""
	if env != nil {
		cwd = env["PWD"]
	}

	if r.deps.Render == nil {
		return 0
	}
	out, err := r.deps.Render.Render(ctx, port.RenderRequest{
		HostID:        *host,
		RawStdin:      rawStdin,
		Env:           env,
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
