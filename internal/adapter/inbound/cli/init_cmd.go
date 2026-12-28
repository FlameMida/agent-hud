package cli

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"strings"

	"github.com/FlameMida/agent-hud/internal/domain/layout"
	"github.com/FlameMida/agent-hud/internal/port"
)

func (r *Runner) runInit(ctx context.Context, args []string, stdout, stderr io.Writer, env map[string]string) int {
	wantJSON := hasJSONFlag(args)
	fs := flag.NewFlagSet("init", flag.ContinueOnError)
	if wantJSON {
		fs.SetOutput(io.Discard)
	} else if stderr != nil {
		fs.SetOutput(stderr)
	}

	detect := fs.Bool("detect", false, "inspect binary, config, and hosts without writing to disk")
	apply := fs.Bool("apply", false, "apply idempotent initialization")
	hostFilter := fs.String("host", "all", "host filter for --detect (all|claude|agy|pi|codex)")
	hostsFlag := fs.String("hosts", "", "target hosts for --apply (detected|all|none|<h1,h2>)")
	replaceHostsFlag := fs.String("replace-hosts", "", "comma-separated target hosts authorized to replace foreign statusLine")
	preset := fs.String("preset", "", "initial preset (full|compact|minimal|zen)")
	theme := fs.String("theme", "", "initial theme name")
	pathStyle := fs.String("path-style", "", "initial workspace path style")
	locale := fs.String("locale", "", "initial CLI locale")
	hudLocale := fs.String("hud-locale", "", "initial HUD display locale")
	icons := fs.String("icons", "", "initial icon style (unicode|nerd|ascii)")
	valueFormat := fs.String("value-format", "", "initial metrics value format")
	barStyle := fs.String("bar-style", "", "initial metrics bar style")
	currency := fs.String("currency", "", "initial cost currency")
	pkgDir := fs.String("package-dir", "", "local package path or source for pi wiring")
	noInstallBin := fs.Bool("no-install-binary", false, "skip installing the binary into the stable data directory")
	noModifyPath := fs.Bool("no-modify-path", false, "skip modifying symlink, shell rc files, or Windows PATH")
	noSkill := fs.Bool("no-skill", false, "skip installing or updating managed SKILL.md copies")
	expectedSHA := fs.String("expected-sha256", "", "optimistic-lock expected SHA-256 of global config.jsonc")
	cwdFlag := fs.String("cwd", "", "workspace working directory")
	asJSON := fs.Bool("json", false, "output structured JSON")

	emitErr := func(code, msg string, exitCode int) int {
		if wantJSON || *asJSON {
			writeJSONError(stdout, code, msg)
		} else if stderr != nil {
			_, _ = fmt.Fprintln(stderr, layout.RedactText(msg))
		}
		return exitCode
	}

	if err := fs.Parse(args); err != nil {
		return emitErr("invalid_args", err.Error(), 2)
	}
	if fs.NArg() > 0 {
		return emitErr("invalid_args", fmt.Sprintf("unexpected arguments: %v", fs.Args()), 2)
	}
	if *detect == *apply {
		return emitErr("invalid_args", "exactly one of --detect or --apply must be specified", 2)
	}
	if r.deps.Init == nil {
		return emitErr("unavailable", "init service unavailable", 1)
	}

	cwd := resolveCLICWD(fs, *cwdFlag, env)

	if *detect {
		rep, err := r.deps.Init.Detect(ctx, port.InitDetectRequest{
			HostFilter: *hostFilter,
			CWD:        cwd,
			Env:        env,
		})
		if err != nil {
			return emitErr("invalid_args", err.Error(), 2)
		}
		if *asJSON {
			enc, _ := json.MarshalIndent(rep, "", "  ")
			if stdout != nil {
				_, _ = fmt.Fprintln(stdout, string(enc))
			}
			return 0
		}
		if stdout != nil {
			_, _ = fmt.Fprintf(stdout, "binary: stable=%s exists=%v in_path=%v shadowed=%v\n",
				rep.Binary.StablePath, rep.Binary.StableExists, rep.Binary.InPath, rep.Binary.PathShadowed)
			if rep.Binary.PathGuidance != "" {
				_, _ = fmt.Fprintf(stdout, "path guidance (%s): %s\n", rep.Binary.Shell, rep.Binary.PathGuidance)
			}
			_, _ = fmt.Fprintf(stdout, "config: %s exists=%v valid=%v\n",
				rep.Config.GlobalPath, rep.Config.GlobalExists, rep.Config.GlobalValid)
			for _, h := range rep.Hosts {
				_, _ = fmt.Fprintf(stdout, "  %-6s detected=%v wired=%v foreign=%v recommended=%v\n",
					h.Host, h.Detected, h.Wired, h.ForeignOwner, h.RecommendedSelect)
			}
		}
		return 0
	}

	visited := make(map[string]bool)
	fs.Visit(func(f *flag.Flag) {
		visited[f.Name] = true
	})

	explicitCfg := visited["preset"] || visited["theme"] || visited["path-style"] ||
		visited["locale"] || visited["hud-locale"] || visited["icons"] ||
		visited["value-format"] || visited["bar-style"] || visited["currency"]

	selector := "detected"
	var hosts []string
	if visited["hosts"] {
		raw := strings.ToLower(strings.TrimSpace(*hostsFlag))
		switch raw {
		case "detected", "all", "none":
			selector = raw
		default:
			selector = "explicit"
			hosts = splitCSVHosts(*hostsFlag)
		}
	}
	var replaceHosts []string
	if visited["replace-hosts"] {
		replaceHosts = splitCSVHosts(*replaceHostsFlag)
	}

	rep, exitCode, err := r.deps.Init.Apply(ctx, port.InitApplyRequest{
		Hosts:               hosts,
		HostSelector:        selector,
		ReplaceHosts:        replaceHosts,
		Preset:              *preset,
		Theme:               *theme,
		PathStyle:           *pathStyle,
		Locale:              *locale,
		HUDLocale:           *hudLocale,
		Icons:               *icons,
		ValueFormat:         *valueFormat,
		BarStyle:            *barStyle,
		Currency:            *currency,
		PackageDir:          *pkgDir,
		NoInstallBinary:     *noInstallBin,
		NoModifyPath:        *noModifyPath,
		NoSkill:             *noSkill,
		CheckSHA256:         visited["expected-sha256"],
		ExpectedSHA256:      *expectedSHA,
		CWD:                 cwd,
		Env:                 env,
		ExplicitConfigFlags: explicitCfg,
	})

	if *asJSON {
		if exitCode == 2 {
			code := rep.ErrorCode
			if code == "" {
				code = "invalid_args"
			}
			msg := rep.Error
			if msg == "" && err != nil {
				msg = err.Error()
			}
			writeJSONError(stdout, code, msg)
			return 2
		}
		enc, _ := json.MarshalIndent(rep, "", "  ")
		if stdout != nil {
			_, _ = fmt.Fprintln(stdout, string(enc))
		}
		return exitCode
	}

	if err != nil {
		if stderr != nil {
			_, _ = fmt.Fprintln(stderr, layout.RedactText(err.Error()))
		}
		return exitCode
	}
	if stdout != nil {
		_, _ = fmt.Fprintf(stdout, "init ok (binary=%s config=%s)\n", rep.Binary.Action, rep.ConfigAction)
		for _, h := range rep.Hosts {
			_, _ = fmt.Fprintf(stdout, "  %-6s %s\n", h.Host, h.Status)
		}
		if rep.Binary.PathGuidance != "" {
			_, _ = fmt.Fprintf(stdout, "path guidance (%s): %s\n", rep.Binary.Shell, rep.Binary.PathGuidance)
		}
	}
	if stderr != nil {
		for _, h := range rep.Hosts {
			if h.SkillStatus == "error" {
				_, _ = fmt.Fprintf(stderr, "warning: managed skill sync failed for %s: %s\n", h.Host, layout.RedactText(h.SkillError))
			}
		}
	}
	return exitCode
}

func splitCSVHosts(raw string) []string {
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		t := strings.ToLower(strings.TrimSpace(p))
		if t != "" {
			out = append(out, t)
		}
	}
	return out
}
