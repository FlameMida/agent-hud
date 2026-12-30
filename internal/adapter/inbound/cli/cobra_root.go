package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"sync"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/i18n"
	"github.com/FlameMida/agent-hud/internal/port"
)

// cobraRunConfig holds per-invocation I/O, locale, translator, and mutable flags
// bound to a freshly constructed Cobra command tree (zero global mutable state).
type cobraRunConfig struct {
	Ctx      context.Context
	Stdin    io.Reader
	Stdout   io.Writer
	Stderr   io.Writer
	Env      map[string]string
	Locale   string
	Tr       port.Translator
	Verbose  bool
	ExitCode int
}

type rootCmdBuildObserverKey struct{}

// withRootCmdBuildObserver attaches a concurrency-safe construction observer to ctx
// for whitebox verification that hot-path & exact 1-arg version commands construct zero Cobra trees.
func withRootCmdBuildObserver(ctx context.Context, fn func()) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, rootCmdBuildObserverKey{}, fn)
}

func notifyRootCmdBuild(ctx context.Context) {
	if ctx == nil {
		return
	}
	if fn, ok := ctx.Value(rootCmdBuildObserverKey{}).(func()); ok && fn != nil {
		fn()
	}
}

var disableMousetrapOnce sync.Once

func disableCobraMousetrap() {
	disableMousetrapOnce.Do(func() {
		cobra.MousetrapHelpText = ""
	})
}

type localeCatalogChecker interface {
	HasLocaleCatalog(tag string) bool
}

func isUnsetOrPOSIXLocale(raw string) bool {
	s := strings.TrimSpace(raw)
	if s == "" || strings.EqualFold(s, "auto") {
		return true
	}
	if idx := strings.IndexAny(s, ".@"); idx >= 0 {
		s = s[:idx]
	}
	low := strings.ToLower(strings.TrimSpace(s))
	return low == "" || low == "c" || low == "posix"
}

func isBuiltinCLILocale(raw string) bool {
	s := strings.TrimSpace(raw)
	if idx := strings.IndexAny(s, ".@"); idx >= 0 {
		s = s[:idx]
	}
	s = strings.ToLower(strings.ReplaceAll(strings.TrimSpace(s), "_", "-"))
	switch {
	case s == "en" || strings.HasPrefix(s, "en-"):
		return true
	case s == "zh" || strings.HasPrefix(s, "zh-"):
		return true
	case s == "ja" || strings.HasPrefix(s, "ja-"):
		return true
	case s == "ko" || strings.HasPrefix(s, "ko-"):
		return true
	default:
		return false
	}
}

func explicitCLIEnvLocale(env map[string]string, tr port.Translator) string {
	if env == nil {
		return ""
	}
	raw := strings.TrimSpace(env["AGENT_HUD_LOCALE"])
	if isUnsetOrPOSIXLocale(raw) {
		return ""
	}
	if tr != nil {
		if checker, ok := tr.(localeCatalogChecker); ok {
			if !checker.HasLocaleCatalog(raw) {
				return ""
			}
			return raw
		}
	}
	if !isBuiltinCLILocale(raw) {
		return ""
	}
	return raw
}

// resolveCLILocale resolves the CLI display locale using only global config
// (LoadEffective("", ""), never reading caller workspace PWD to preserve NoWorkspace isolation).
// Missing or corrupt global config falls back silently to the environment chain and "en".
func resolveCLILocale(env map[string]string, cfgStore port.ConfigStore, tr port.Translator) string {
	if tr == nil {
		tr, _ = i18n.NewEmbedTranslator("")
	}
	if exp := explicitCLIEnvLocale(env, tr); exp != "" {
		if tr != nil {
			return tr.ResolveLocale(exp, env)
		}
		return exp
	}
	configured := "auto"
	if cfgStore != nil {
		if prof, _, err := cfgStore.LoadEffective("", ""); err == nil && strings.TrimSpace(prof.Locale) != "" {
			configured = prof.Locale
		}
	}
	if tr != nil {
		return tr.ResolveLocale(configured, env)
	}
	return "en"
}

// strictHelpValue implements pflag.Value for -h/--help so that help cannot be
// canceled by --help=false, -h=0, -hh=false, or malformed values even when
// pflag is invoked directly without preflight normalization.
type strictHelpValue struct {
	val bool
}

func (v *strictHelpValue) String() string {
	return strconv.FormatBool(v.val)
}

func (v *strictHelpValue) Set(s string) error {
	b, err := strconv.ParseBool(s)
	if err != nil {
		return err
	}
	if !b {
		return errors.New("cannot disable help flag")
	}
	v.val = true
	return nil
}

func (v *strictHelpValue) Type() string {
	return "bool"
}

func (v *strictHelpValue) IsBoolFlag() bool {
	return true
}

func isTruthyHelpFlag(tok string) (isHelp bool, err error) {
	name, val, hasEq := splitFlagToken(tok)
	if name != "--help" && name != "-help" && name != "-h" {
		return false, nil
	}
	if !hasEq {
		return true, nil
	}
	b, parseErr := strconv.ParseBool(val)
	if parseErr != nil {
		return true, fmt.Errorf("invalid boolean value %q for %s: %w", val, name, parseErr)
	}
	if !b {
		return true, fmt.Errorf("cannot disable help flag: %s", tok)
	}
	return true, nil
}

func isVerboseFlag(tok string) (isVerbose bool, normalized string, err error) {
	name, val, hasEq := splitFlagToken(tok)
	if name != "--verbose" && name != "-verbose" {
		return false, "", nil
	}
	if !hasEq {
		return true, "--verbose", nil
	}
	if _, parseErr := strconv.ParseBool(val); parseErr != nil {
		return true, "", fmt.Errorf("invalid boolean value %q for --verbose: %w", val, parseErr)
	}
	return true, "--verbose=" + val, nil
}

func isInteractiveConfigFlag(tok string) (ok bool, err error) {
	if isHelp, helpErr := isTruthyHelpFlag(tok); isHelp {
		return helpErr == nil, helpErr
	}
	if isVerb, _, verbErr := isVerboseFlag(tok); isVerb {
		return verbErr == nil, verbErr
	}
	name, val, hasEq := splitFlagToken(tok)
	switch name {
	case "--project", "-project", "--wizard", "-wizard", "--no-modify-path", "-no-modify-path":
		if hasEq {
			if _, parseErr := strconv.ParseBool(val); parseErr != nil {
				return false, fmt.Errorf("invalid boolean value %q for %s: %w", val, name, parseErr)
			}
		}
		return true, nil
	default:
		return false, nil
	}
}

// preflightGuardFlags performs token-aware scanning across command arguments
// (stopping at '--' and skipping value tokens of value-taking flags) to reject:
//  1. Explicit false/malformed help flags (--help=false, -h=0, -hh=false, -hh=0, -hh=f, etc.)
//  2. Go test flags in flag position (-test.*, --test.*) which pflag v1.1.0 would silently ignore.
func preflightGuardFlags(args []string) error {
	for i := 0; i < len(args); i++ {
		tok := args[i]
		if tok == "--" {
			break
		}
		if !strings.HasPrefix(tok, "-") || tok == "-" {
			continue
		}
		if strings.HasPrefix(tok, "-test.") || strings.HasPrefix(tok, "--test.") {
			return fmt.Errorf("unknown flag: %s", tok)
		}
		if isHelp, err := isTruthyHelpFlag(tok); isHelp {
			if err != nil {
				return err
			}
			continue
		}
		name, val, hasEq := splitFlagToken(tok)
		// Grouped short flags containing 'h' with explicit '=' (e.g., -hh=false, -hh=0, -hh=f).
		if strings.HasPrefix(name, "-") && !strings.HasPrefix(name, "--") && hasEq {
			rawName := strings.TrimPrefix(name, "-")
			if !isKnownCompatLongFlag(rawName) && strings.ContainsRune(rawName, 'h') {
				b, err := strconv.ParseBool(val)
				if err != nil || !b {
					return fmt.Errorf("cannot disable help flag: %s", tok)
				}
			}
		}
		if !hasEq && isValueTakingFlagToken(tok) {
			i++
		}
	}
	return nil
}

// normalizeCompatFlags rewrites supported legacy single-dash long flags (such as
// -host, -json, -project) into double-dash form while stopping immediately at '--'
// and preserving flag-shaped values after value-taking flags verbatim.
func normalizeCompatFlags(args []string) []string {
	out := make([]string, 0, len(args))
	for i := 0; i < len(args); i++ {
		tok := args[i]
		if tok == "--" {
			out = append(out, args[i:]...)
			break
		}
		if strings.HasPrefix(tok, "--") {
			name, _, hasEq := splitFlagToken(tok)
			bare := strings.TrimPrefix(name, "--")
			out = append(out, tok)
			if !hasEq && isValueFlagName(bare) && i+1 < len(args) {
				i++
				out = append(out, args[i])
			}
			continue
		}
		if strings.HasPrefix(tok, "-") && len(tok) > 2 {
			name, val, hasEq := splitFlagToken(tok)
			bare := strings.TrimPrefix(name, "-")
			if isKnownCompatLongFlag(bare) {
				rewritten := "--" + bare
				if hasEq {
					rewritten += "=" + val
				}
				out = append(out, rewritten)
				if !hasEq && isValueFlagName(bare) && i+1 < len(args) {
					i++
					out = append(out, args[i])
				}
				continue
			}
		}
		out = append(out, tok)
	}
	return out
}

// normalizeRootArgs validates root-level prefix grammar, rewrites root -p/--popup
// shortcuts to inspect, guards config/path positional & terminal help forms,
// blocks help-cancellation & flag-position -test.* flags, and normalizes legacy single-dash flags.
func normalizeRootArgs(args []string) ([]string, error) {
	if len(args) == 0 {
		return []string{}, nil
	}
	// Cobra shell completion runtime directives pass arbitrary partial tokens directly.
	if args[0] == "__complete" || args[0] == "__completeNoDesc" {
		cp := make([]string, len(args))
		copy(cp, args)
		return cp, nil
	}

	var prefixVerbose []string
	sawRootHelp := false
	i := 0
	for i < len(args) && strings.HasPrefix(args[i], "-") {
		tok := args[i]
		if tok == "--" {
			return nil, fmt.Errorf("unexpected '--' before command")
		}
		if isVerb, norm, err := isVerboseFlag(tok); isVerb {
			if err != nil {
				return nil, err
			}
			prefixVerbose = append(prefixVerbose, norm)
			i++
			continue
		}
		if isHelp, err := isTruthyHelpFlag(tok); isHelp {
			if err != nil {
				return nil, err
			}
			sawRootHelp = true
			i++
			continue
		}
		// Root-level -p / --popup shortcut (must not follow --help).
		name, val, hasEq := splitFlagToken(tok)
		if name == "-p" || name == "--popup" || name == "-popup" {
			if sawRootHelp {
				return nil, fmt.Errorf("unexpected %s after --help", tok)
			}
			if hasEq {
				b, err := strconv.ParseBool(val)
				if err != nil || !b {
					return nil, fmt.Errorf("invalid value for %s", tok)
				}
			}
			rest := make([]string, 0, 1+len(args)-(i+1))
			rest = append(rest, "inspect")
			rest = append(rest, args[i+1:]...)
			if err := preflightGuardFlags(rest[1:]); err != nil {
				return nil, err
			}
			normRest := normalizeCompatFlags(rest)
			out := make([]string, 0, len(prefixVerbose)+len(normRest))
			out = append(out, prefixVerbose...)
			out = append(out, normRest...)
			return out, nil
		}
		// Any other flag before a command name (including misplaced leaf flags like --apply=true,
		// --fix=true, --project=true, --json=true, -apply=true, -test.v, extra -v/--version) is rejected.
		return nil, fmt.Errorf("flag must appear after the command: %s", tok)
	}

	if sawRootHelp {
		if i < len(args) {
			return nil, fmt.Errorf("unexpected arguments after --help: %s", args[i])
		}
		return []string{"--help"}, nil
	}

	if i >= len(args) {
		// Only --verbose was passed with no command: render root help.
		return append([]string{}, prefixVerbose...), nil
	}

	rest := args[i:]
	// Preflight guard across all tokens after the command name.
	if err := preflightGuardFlags(rest[1:]); err != nil {
		return nil, err
	}

	switch rest[0] {
	case "config":
		if len(rest) > 1 {
			sub := rest[1]
			if isHelp, err := isTruthyHelpFlag(sub); isHelp {
				if err != nil {
					return nil, err
				}
				for _, extra := range rest[2:] {
					if isVerb, _, vErr := isVerboseFlag(extra); isVerb {
						if vErr != nil {
							return nil, vErr
						}
						continue
					}
					if isH, hErr := isTruthyHelpFlag(extra); isH {
						if hErr != nil {
							return nil, hErr
						}
						continue
					}
					return nil, fmt.Errorf("unexpected argument after config --help: %s", extra)
				}
				return []string{"config", "--help"}, nil
			}
			if strings.HasPrefix(sub, "-") {
				for _, tok := range rest[1:] {
					if !strings.HasPrefix(tok, "-") {
						return nil, fmt.Errorf("flag must appear after config subcommand: %s", sub)
					}
					ok, fErr := isInteractiveConfigFlag(tok)
					if fErr != nil {
						return nil, fErr
					}
					if !ok {
						return nil, fmt.Errorf("unknown flag for interactive config: %s", tok)
					}
				}
			}
		}

	case "path":
		if len(rest) == 1 {
			return nil, errors.New("path requires a subcommand: status, install, or uninstall")
		}
		sub := rest[1]
		if isHelp, err := isTruthyHelpFlag(sub); isHelp {
			if err != nil {
				return nil, err
			}
			for _, extra := range rest[2:] {
				if isVerb, _, vErr := isVerboseFlag(extra); isVerb {
					if vErr != nil {
						return nil, vErr
					}
					continue
				}
				if isH, hErr := isTruthyHelpFlag(extra); isH {
					if hErr != nil {
						return nil, hErr
					}
					continue
				}
				return nil, fmt.Errorf("unexpected argument after path --help: %s", extra)
			}
			return []string{"path", "--help"}, nil
		}
		switch sub {
		case "status", "install", "uninstall":
		default:
			if strings.HasPrefix(sub, "-") {
				return nil, fmt.Errorf("path requires a subcommand before %s (expected status, install, or uninstall)", sub)
			}
			return nil, fmt.Errorf("unknown path action %q (expected status, install, or uninstall)", sub)
		}
	}

	normRest := normalizeCompatFlags(rest)
	out := make([]string, 0, len(prefixVerbose)+len(normRest))
	out = append(out, prefixVerbose...)
	out = append(out, normRest...)
	return out, nil
}

func safeWriter(w io.Writer) io.Writer {
	if w == nil {
		return io.Discard
	}
	return w
}

func safeReader(r io.Reader) io.Reader {
	if r == nil {
		return strings.NewReader("")
	}
	return r
}

func inferHelpCmdPath(rawArgs []string) string {
	for _, tok := range rawArgs {
		if strings.HasPrefix(tok, "-") {
			continue
		}
		switch tok {
		case "setup", "config", "inspect", "preview", "doctor", "update",
			"init", "wire", "unwire", "path", "sync", "uninstall", "version", "completion", "help":
			return "agent-hud " + tok
		default:
			return "agent-hud"
		}
	}
	return "agent-hud"
}

func resolvePFlagCWD(fs *pflag.FlagSet, cwdFlag string, env map[string]string) string {
	if fs != nil && fs.Changed("cwd") {
		if strings.TrimSpace(cwdFlag) != "" {
			return cwdFlag
		}
		return ""
	}
	if env != nil && strings.TrimSpace(env["PWD"]) != "" {
		return env["PWD"]
	}
	return ""
}

// newRootCmd constructs the explicit zero-init Cobra command tree for a single invocation.
func newRootCmd(r *Runner, cfg *cobraRunConfig) *cobra.Command {
	notifyRootCmdBuild(cfg.Ctx)

	t := func(key string, data map[string]any) string {
		if cfg.Tr != nil {
			return cfg.Tr.Text(cfg.Locale, key, data)
		}
		return key
	}

	root := &cobra.Command{
		Use:           "agent-hud",
		Short:         t("cli.help.tagline", nil),
		SilenceUsage:  true,
		SilenceErrors: true,
		Args: func(cmd *cobra.Command, args []string) error {
			if len(args) > 0 {
				return fmt.Errorf("unknown command: %s", args[0])
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg.ExitCode = 0
			return cmd.Help()
		},
	}

	root.CompletionOptions.DisableDefaultCmd = true
	root.SetIn(safeReader(cfg.Stdin))
	root.SetOut(safeWriter(cfg.Stdout))
	root.SetErr(safeWriter(cfg.Stderr))

	root.AddGroup(
		&cobra.Group{ID: "core", Title: t("cli.help.group.core", nil)},
		&cobra.Group{ID: "lifecycle", Title: t("cli.help.group.lifecycle", nil)},
	)

	root.PersistentFlags().SortFlags = false
	root.PersistentFlags().BoolVar(&cfg.Verbose, "verbose", false, t("cli.flag.verbose", nil))

	// Register public commands (internal render/hook/daemon/mcp are never registered in Cobra).
	root.AddCommand(
		newSetupCmd(r, cfg),
		newConfigCmd(r, cfg),
		newInspectCmd(r, cfg),
		newPreviewCmd(r, cfg),
		newDoctorCmd(r, cfg),
		newUpdateCmd(r, cfg),
		newInitCmd(r, cfg),
		newWireCmd(r, cfg),
		newUnwireCmd(r, cfg),
		newPathCmd(r, cfg),
		newSyncCmd(r, cfg),
		newUninstallCmd(r, cfg),
		newVersionCmd(cfg),
		newCompletionCmd(cfg),
	)

	root.SetHelpCommand(newLocalizedHelpCmd(cfg))
	root.InitDefaultHelpCmd()

	configureLocalizedHelp(root, cfg)
	return root
}

// executeCobra is the single non-hot-path CLI execution entry point.
func (r *Runner) executeCobra(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer, env map[string]string) int {
	disableCobraMousetrap()

	tr := r.deps.Translator
	if tr == nil {
		tr, _ = i18n.NewEmbedTranslator("")
	}
	loc := resolveCLILocale(env, r.deps.ConfigStore, tr)
	wantJSON := wantsJSONEnvelope(args)

	emitFrameworkErr := func(cmdPath string, err error) int {
		if wantJSON {
			writeJSONError(stdout, "invalid_args", err.Error())
			return 2
		}
		renderFrameworkError(stderr, env, tr, loc, cmdPath, err)
		return 2
	}

	normalized, normErr := normalizeRootArgs(args)
	if normErr != nil {
		return emitFrameworkErr(inferHelpCmdPath(args), normErr)
	}

	cfg := &cobraRunConfig{
		Ctx:    ctx,
		Stdin:  stdin,
		Stdout: stdout,
		Stderr: stderr,
		Env:    env,
		Locale: loc,
		Tr:     tr,
	}

	root := newRootCmd(r, cfg)
	// Always pass a non-nil slice so Cobra never falls back to os.Args[1:].
	if normalized == nil {
		normalized = []string{}
	}
	root.SetArgs(normalized)

	executedCmd, err := root.ExecuteContextC(ctx)
	if err != nil {
		cmdPath := "agent-hud"
		if executedCmd != nil && strings.TrimSpace(executedCmd.CommandPath()) != "" {
			cmdPath = executedCmd.CommandPath()
		}
		return emitFrameworkErr(cmdPath, err)
	}
	return cfg.ExitCode
}
