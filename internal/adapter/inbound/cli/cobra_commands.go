package cli

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"
)

func trText(cfg *cobraRunConfig, key string) string {
	if cfg.Tr != nil {
		return cfg.Tr.Text(cfg.Locale, key, nil)
	}
	return key
}

func newSetupCmd(r *Runner, cfg *cobraRunConfig) *cobra.Command {
	var noModifyPath bool
	cmd := &cobra.Command{
		Use:     "setup",
		GroupID: "core",
		Short:   trText(cfg, "cli.help.cmd.setup"),
		Args:    cobra.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error {
			cfg.ExitCode = r.execSetup(c.Context(), noModifyPath, cfg.Stdin, cfg.Stdout, cfg.Stderr, cfg.Env)
			return nil
		},
	}
	cmd.Flags().SortFlags = false
	cmd.Flags().BoolVar(&noModifyPath, "no-modify-path", false, trText(cfg, "cli.flag.no_modify_path"))
	return cmd
}

func newConfigCmd(r *Runner, cfg *cobraRunConfig) *cobra.Command {
	var project, wizard, noModifyPath bool
	cmd := &cobra.Command{
		Use:     "config",
		GroupID: "core",
		Short:   trText(cfg, "cli.help.cmd.config"),
		Long:    trText(cfg, "cli.help.cmd.config.long"),
		Args: func(_ *cobra.Command, args []string) error {
			if len(args) > 0 {
				return fmt.Errorf("unknown config subcommand: %s", args[0])
			}
			return nil
		},
		RunE: func(c *cobra.Command, _ []string) error {
			cfg.ExitCode = r.execConfigInteractive(c.Context(), project, wizard, noModifyPath, cfg.Stdin, cfg.Stdout, cfg.Stderr, cfg.Env)
			return nil
		},
	}
	cmd.Flags().SortFlags = false
	cmd.Flags().BoolVar(&project, "project", false, trText(cfg, "cli.flag.project"))
	cmd.Flags().BoolVar(&wizard, "wizard", false, trText(cfg, "cli.flag.wizard"))
	cmd.Flags().BoolVar(&noModifyPath, "no-modify-path", false, trText(cfg, "cli.flag.no_modify_path"))

	cmd.AddCommand(
		newConfigInspectCmd(r, cfg),
		newConfigApplyCmd(r, cfg),
		newConfigThemesCmd(r, cfg),
		newConfigPreviewCmd(r, cfg),
		newConfigGetCmd(r, cfg),
		newConfigSetCmd(r, cfg),
		newConfigUnsetCmd(r, cfg),
		newConfigUndoCmd(r, cfg),
		newConfigResetCmd(r, cfg),
		newConfigSchemaCmd(r, cfg),
	)
	return cmd
}

func newConfigInspectCmd(r *Runner, cfg *cobraRunConfig) *cobra.Command {
	var project, asJSON bool
	var cwdFlag string
	cmd := &cobra.Command{
		Use:   "inspect",
		Short: trText(cfg, "cli.help.cmd.config.inspect"),
		Args:  cobra.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error {
			cwd := resolvePFlagCWD(c.Flags(), cwdFlag, cfg.Env)
			cfg.ExitCode = r.execConfigInspect(project, cwd, asJSON, cfg.Verbose, cfg.Locale, cfg.Tr, cfg.Stdout, cfg.Stderr, cfg.Env)
			return nil
		},
	}
	cmd.Flags().SortFlags = false
	cmd.Flags().BoolVar(&project, "project", false, trText(cfg, "cli.flag.project"))
	cmd.Flags().StringVar(&cwdFlag, "cwd", "", trText(cfg, "cli.flag.cwd"))
	cmd.Flags().BoolVar(&asJSON, "json", false, trText(cfg, "cli.flag.json"))
	return cmd
}

func newConfigApplyCmd(r *Runner, cfg *cobraRunConfig) *cobra.Command {
	var project, patchStdin, dryRun, asJSON bool
	var cwdFlag, patchJSON, expectedSHA string
	var setFlags, unsetFlags []string
	cmd := &cobra.Command{
		Use:   "apply",
		Short: trText(cfg, "cli.help.cmd.config.apply"),
		Args:  cobra.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error {
			cwd := resolvePFlagCWD(c.Flags(), cwdFlag, cfg.Env)
			cfg.ExitCode = r.execConfigApply(configApplyParams{
				Project:      project,
				CWD:          cwd,
				SetFlags:     setFlags,
				UnsetFlags:   unsetFlags,
				PatchJSON:    patchJSON,
				PatchJSONSet: c.Flags().Changed("patch-json"),
				PatchStdin:   patchStdin,
				ExpectedSHA:  expectedSHA,
				CheckSHA:     c.Flags().Changed("expected-sha256"),
				DryRun:       dryRun,
				AsJSON:       asJSON,
				Verbose:      cfg.Verbose,
				Locale:       cfg.Locale,
				Tr:           cfg.Tr,
				Env:          cfg.Env,
			}, cfg.Stdin, cfg.Stdout, cfg.Stderr)
			return nil
		},
	}
	cmd.Flags().SortFlags = false
	cmd.Flags().BoolVar(&project, "project", false, trText(cfg, "cli.flag.project"))
	cmd.Flags().StringVar(&cwdFlag, "cwd", "", trText(cfg, "cli.flag.cwd"))
	cmd.Flags().StringArrayVar(&setFlags, "set", nil, trText(cfg, "cli.flag.set"))
	cmd.Flags().StringArrayVar(&unsetFlags, "unset", nil, trText(cfg, "cli.flag.unset"))
	cmd.Flags().StringVar(&patchJSON, "patch-json", "", trText(cfg, "cli.flag.patch_json"))
	cmd.Flags().BoolVar(&patchStdin, "patch-stdin", false, trText(cfg, "cli.flag.patch_stdin"))
	cmd.Flags().StringVar(&expectedSHA, "expected-sha256", "", trText(cfg, "cli.flag.expected_sha256"))
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, trText(cfg, "cli.flag.dry_run"))
	cmd.Flags().BoolVar(&asJSON, "json", false, trText(cfg, "cli.flag.json"))
	return cmd
}

func newConfigThemesCmd(r *Runner, cfg *cobraRunConfig) *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "themes",
		Short: trText(cfg, "cli.help.cmd.config.themes"),
		Args:  cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			cfg.ExitCode = r.execConfigThemes(asJSON, cfg.Verbose, cfg.Locale, cfg.Tr, cfg.Stdout, cfg.Stderr, cfg.Env)
			return nil
		},
	}
	cmd.Flags().SortFlags = false
	cmd.Flags().BoolVar(&asJSON, "json", false, trText(cfg, "cli.flag.json"))
	return cmd
}

func newConfigPreviewCmd(r *Runner, cfg *cobraRunConfig) *cobra.Command {
	var host, format, preset, theme, pathStyle, locale, hudLocale, icons, cwdFlag string
	var width int
	var setFlags, unsetFlags []string
	var project, asJSON bool
	cmd := &cobra.Command{
		Use:   "preview",
		Short: trText(cfg, "cli.help.cmd.config.preview"),
		Args:  cobra.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error {
			cwd := resolvePFlagCWD(c.Flags(), cwdFlag, cfg.Env)
			cfg.ExitCode = r.execConfigPreview(c.Context(), configPreviewParams{
				Host:       host,
				Width:      width,
				Format:     format,
				Preset:     preset,
				Theme:      theme,
				PathStyle:  pathStyle,
				Locale:     locale,
				HUDLocale:  hudLocale,
				Icons:      icons,
				SetFlags:   setFlags,
				UnsetFlags: unsetFlags,
				Project:    project,
				CWD:        cwd,
				AsJSON:     asJSON,
			}, cfg.Stdout, cfg.Stderr, cfg.Env)
			return nil
		},
	}
	cmd.Flags().SortFlags = false
	cmd.Flags().StringVar(&host, "host", "claude", trText(cfg, "cli.flag.host"))
	cmd.Flags().IntVar(&width, "width", 120, trText(cfg, "cli.flag.width"))
	cmd.Flags().StringVar(&format, "format", "ansi", trText(cfg, "cli.flag.format"))
	cmd.Flags().StringVar(&preset, "preset", "", trText(cfg, "cli.flag.preset"))
	cmd.Flags().StringVar(&theme, "theme", "", trText(cfg, "cli.flag.theme"))
	cmd.Flags().StringVar(&pathStyle, "path-style", "", trText(cfg, "cli.flag.path_style"))
	cmd.Flags().StringVar(&locale, "locale", "", trText(cfg, "cli.flag.locale"))
	cmd.Flags().StringVar(&hudLocale, "hud-locale", "", trText(cfg, "cli.flag.hud_locale"))
	cmd.Flags().StringVar(&icons, "icons", "", trText(cfg, "cli.flag.icons"))
	cmd.Flags().StringArrayVar(&setFlags, "set", nil, trText(cfg, "cli.flag.set"))
	cmd.Flags().StringArrayVar(&unsetFlags, "unset", nil, trText(cfg, "cli.flag.unset"))
	cmd.Flags().BoolVar(&project, "project", false, trText(cfg, "cli.flag.project"))
	cmd.Flags().StringVar(&cwdFlag, "cwd", "", trText(cfg, "cli.flag.cwd"))
	cmd.Flags().BoolVar(&asJSON, "json", false, trText(cfg, "cli.flag.json"))
	return cmd
}

func newConfigGetCmd(r *Runner, cfg *cobraRunConfig) *cobra.Command {
	var project bool
	cmd := &cobra.Command{
		Use:   "get [path]",
		Short: trText(cfg, "cli.help.cmd.config.get"),
		Args:  cobra.MaximumNArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			_ = project
			dotPath := ""
			if len(args) == 1 {
				dotPath = args[0]
			}
			cfg.ExitCode = r.execConfigGet(dotPath, cfg.Stdout, cfg.Stderr, cfg.Env)
			return nil
		},
	}
	cmd.Flags().SortFlags = false
	cmd.Flags().BoolVar(&project, "project", false, trText(cfg, "cli.flag.project"))
	return cmd
}

func newConfigSetCmd(r *Runner, cfg *cobraRunConfig) *cobra.Command {
	var project bool
	cmd := &cobra.Command{
		Use:   "set <key=value>...",
		Short: trText(cfg, "cli.help.cmd.config.set"),
		Args:  cobra.ArbitraryArgs,
		RunE: func(_ *cobra.Command, args []string) error {
			cfg.ExitCode = r.execConfigSet(project, args, cfg.Stderr, cfg.Env)
			return nil
		},
	}
	cmd.Flags().SortFlags = false
	cmd.Flags().BoolVar(&project, "project", false, trText(cfg, "cli.flag.project"))
	return cmd
}

func newConfigUnsetCmd(r *Runner, cfg *cobraRunConfig) *cobra.Command {
	var project bool
	cmd := &cobra.Command{
		Use:   "unset <key>...",
		Short: trText(cfg, "cli.help.cmd.config.unset"),
		Args:  cobra.ArbitraryArgs,
		RunE: func(_ *cobra.Command, args []string) error {
			cfg.ExitCode = r.execConfigUnset(project, args, cfg.Stderr, cfg.Env)
			return nil
		},
	}
	cmd.Flags().SortFlags = false
	cmd.Flags().BoolVar(&project, "project", false, trText(cfg, "cli.flag.project"))
	return cmd
}

func newConfigUndoCmd(r *Runner, cfg *cobraRunConfig) *cobra.Command {
	var project, asJSON bool
	var cwdFlag string
	cmd := &cobra.Command{
		Use:   "undo",
		Short: trText(cfg, "cli.help.cmd.config.undo"),
		Args:  cobra.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error {
			cwd := resolvePFlagCWD(c.Flags(), cwdFlag, cfg.Env)
			cfg.ExitCode = r.execConfigUndoReset("undo", project, cwd, asJSON, cfg.Verbose, cfg.Locale, cfg.Tr, cfg.Stdout, cfg.Stderr, cfg.Env)
			return nil
		},
	}
	cmd.Flags().SortFlags = false
	cmd.Flags().BoolVar(&project, "project", false, trText(cfg, "cli.flag.project"))
	cmd.Flags().StringVar(&cwdFlag, "cwd", "", trText(cfg, "cli.flag.cwd"))
	cmd.Flags().BoolVar(&asJSON, "json", false, trText(cfg, "cli.flag.json"))
	return cmd
}

func newConfigResetCmd(r *Runner, cfg *cobraRunConfig) *cobra.Command {
	var project, asJSON bool
	var cwdFlag string
	cmd := &cobra.Command{
		Use:   "reset",
		Short: trText(cfg, "cli.help.cmd.config.reset"),
		Args:  cobra.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error {
			cwd := resolvePFlagCWD(c.Flags(), cwdFlag, cfg.Env)
			cfg.ExitCode = r.execConfigUndoReset("reset", project, cwd, asJSON, cfg.Verbose, cfg.Locale, cfg.Tr, cfg.Stdout, cfg.Stderr, cfg.Env)
			return nil
		},
	}
	cmd.Flags().SortFlags = false
	cmd.Flags().BoolVar(&project, "project", false, trText(cfg, "cli.flag.project"))
	cmd.Flags().StringVar(&cwdFlag, "cwd", "", trText(cfg, "cli.flag.cwd"))
	cmd.Flags().BoolVar(&asJSON, "json", false, trText(cfg, "cli.flag.json"))
	return cmd
}

func newConfigSchemaCmd(r *Runner, cfg *cobraRunConfig) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "schema",
		Short: trText(cfg, "cli.help.cmd.config.schema"),
		Args:  cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			cfg.ExitCode = r.execConfigSchema(cfg.Stdout, cfg.Stderr)
			return nil
		},
	}
	cmd.Flags().SortFlags = false
	return cmd
}

func newInspectCmd(r *Runner, cfg *cobraRunConfig) *cobra.Command {
	var host, session string
	var listSessions, asJSON, asPlain bool
	cmd := &cobra.Command{
		Use:     "inspect",
		GroupID: "core",
		Short:   trText(cfg, "cli.help.cmd.inspect"),
		Args:    cobra.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error {
			cfg.ExitCode = r.execInspect(c.Context(), host, session, listSessions, asJSON, asPlain, cfg.Stdin, cfg.Stdout, cfg.Stderr, cfg.Env)
			return nil
		},
	}
	cmd.Flags().SortFlags = false
	cmd.Flags().StringVar(&host, "host", "", trText(cfg, "cli.flag.host"))
	cmd.Flags().StringVar(&session, "session", "", trText(cfg, "cli.flag.session"))
	cmd.Flags().BoolVar(&listSessions, "sessions", false, trText(cfg, "cli.flag.sessions"))
	cmd.Flags().BoolVar(&asJSON, "json", false, trText(cfg, "cli.flag.json"))
	cmd.Flags().BoolVar(&asPlain, "plain", false, trText(cfg, "cli.flag.plain"))
	return cmd
}

func newPreviewCmd(r *Runner, cfg *cobraRunConfig) *cobra.Command {
	var host, preset, theme, locale, hudLocale, icons, format string
	var width int
	cmd := &cobra.Command{
		Use:     "preview",
		GroupID: "core",
		Short:   trText(cfg, "cli.help.cmd.preview"),
		Args:    cobra.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error {
			cfg.ExitCode = r.execPreview(c.Context(), host, width, preset, theme, locale, hudLocale, icons, format, cfg.Stdout, cfg.Stderr, cfg.Env)
			return nil
		},
	}
	cmd.Flags().SortFlags = false
	cmd.Flags().StringVar(&host, "host", "claude", trText(cfg, "cli.flag.host"))
	cmd.Flags().IntVar(&width, "width", 120, trText(cfg, "cli.flag.width"))
	cmd.Flags().StringVar(&preset, "preset", "", trText(cfg, "cli.flag.preset"))
	cmd.Flags().StringVar(&theme, "theme", "", trText(cfg, "cli.flag.theme"))
	cmd.Flags().StringVar(&locale, "locale", "", trText(cfg, "cli.flag.locale"))
	cmd.Flags().StringVar(&hudLocale, "hud-locale", "", trText(cfg, "cli.flag.hud_locale"))
	cmd.Flags().StringVar(&icons, "icons", "", trText(cfg, "cli.flag.icons"))
	cmd.Flags().StringVar(&format, "format", "ansi", trText(cfg, "cli.flag.format"))
	return cmd
}

func newDoctorCmd(r *Runner, cfg *cobraRunConfig) *cobra.Command {
	var host, cwdFlag string
	var asJSON, fix bool
	cmd := &cobra.Command{
		Use:     "doctor",
		GroupID: "core",
		Short:   trText(cfg, "cli.help.cmd.doctor"),
		Args:    cobra.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error {
			cwd := resolvePFlagCWD(c.Flags(), cwdFlag, cfg.Env)
			cfg.ExitCode = r.execDoctor(c.Context(), host, cwd, asJSON, fix, cfg.Verbose, cfg.Locale, cfg.Tr, cfg.Stdout, cfg.Stderr, cfg.Env)
			return nil
		},
	}
	cmd.Flags().SortFlags = false
	cmd.Flags().StringVar(&host, "host", "all", trText(cfg, "cli.flag.host_all"))
	cmd.Flags().StringVar(&cwdFlag, "cwd", "", trText(cfg, "cli.flag.cwd"))
	cmd.Flags().BoolVar(&fix, "fix", false, trText(cfg, "cli.flag.fix"))
	cmd.Flags().BoolVar(&asJSON, "json", false, trText(cfg, "cli.flag.json"))
	return cmd
}

func newUpdateCmd(r *Runner, cfg *cobraRunConfig) *cobra.Command {
	var check, force, offline, asJSON bool
	var background, postApply bool
	var host, cfgPath, cwdFlag, fromVersion, expectedVersion, expectedSHA256 string
	cmd := &cobra.Command{
		Use:     "update",
		GroupID: "core",
		Short:   trText(cfg, "cli.help.cmd.update"),
		Long:    trText(cfg, "cli.help.cmd.update.long"),
		Args:    cobra.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error {
			cfg.ExitCode = r.execUpdate(c.Context(), updateCmdParams{
				Check:           check,
				Force:           force,
				Background:      background,
				PostApply:       postApply,
				FromVersion:     fromVersion,
				ExpectedVersion: expectedVersion,
				ExpectedSHA256:  expectedSHA256,
				Host:            host,
				Offline:         offline,
				ConfigPath:      cfgPath,
				ConfigExplicit:  c.Flags().Changed("config"),
				CWD:             cwdFlag,
				CWDExplicit:     c.Flags().Changed("cwd"),
				AsJSON:          asJSON,
				Verbose:         cfg.Verbose,
				Locale:          cfg.Locale,
				Tr:              cfg.Tr,
			}, cfg.Stdout, cfg.Stderr, cfg.Env)
			return nil
		},
	}
	cmd.Flags().SortFlags = false
	cmd.Flags().BoolVar(&check, "check", false, trText(cfg, "cli.flag.update.check"))
	cmd.Flags().BoolVar(&force, "force", false, trText(cfg, "cli.flag.update.force"))
	cmd.Flags().BoolVar(&offline, "offline", false, trText(cfg, "cli.flag.offline"))
	cmd.Flags().StringVar(&host, "host", "", trText(cfg, "cli.flag.update.host"))
	cmd.Flags().StringVar(&cfgPath, "config", "", trText(cfg, "cli.flag.config"))
	cmd.Flags().StringVar(&cwdFlag, "cwd", "", trText(cfg, "cli.flag.cwd"))
	cmd.Flags().BoolVar(&asJSON, "json", false, trText(cfg, "cli.flag.json"))

	// Internal hidden flags (remain fully functional when invoked directly).
	cmd.Flags().BoolVar(&background, "background", false, "internal background mode")
	cmd.Flags().BoolVar(&postApply, "post-apply", false, "internal stage-3 reconciliation")
	cmd.Flags().StringVar(&fromVersion, "from-version", "", "internal previous version")
	cmd.Flags().StringVar(&expectedVersion, "expected-version", "", "internal expected SemVer version")
	cmd.Flags().StringVar(&expectedSHA256, "expected-sha256", "", "internal expected 64-hex SHA-256")
	for _, hidden := range []string{"background", "post-apply", "from-version", "expected-version", "expected-sha256"} {
		_ = cmd.Flags().MarkHidden(hidden)
	}
	return cmd
}

func newInitCmd(r *Runner, cfg *cobraRunConfig) *cobra.Command {
	var p initCmdParams
	cmd := &cobra.Command{
		Use:     "init",
		GroupID: "lifecycle",
		Short:   trText(cfg, "cli.help.cmd.init"),
		Args:    cobra.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error {
			fs := c.Flags()
			p.CWD = resolvePFlagCWD(fs, p.CWDFlag, cfg.Env)
			p.HostsChanged = fs.Changed("hosts")
			p.ReplaceHostsChanged = fs.Changed("replace-hosts")
			p.CheckSHA256 = fs.Changed("expected-sha256")
			p.ExplicitConfigFlags = fs.Changed("preset") || fs.Changed("theme") || fs.Changed("path-style") ||
				fs.Changed("locale") || fs.Changed("hud-locale") || fs.Changed("icons") ||
				fs.Changed("value-format") || fs.Changed("bar-style") || fs.Changed("currency")
			p.Verbose = cfg.Verbose
			p.CLILocale = cfg.Locale
			p.Tr = cfg.Tr
			cfg.ExitCode = r.execInit(c.Context(), p, cfg.Stdout, cfg.Stderr, cfg.Env)
			return nil
		},
	}
	cmd.Flags().SortFlags = false
	cmd.Flags().BoolVar(&p.Detect, "detect", false, trText(cfg, "cli.flag.init.detect"))
	cmd.Flags().BoolVar(&p.Apply, "apply", false, trText(cfg, "cli.flag.init.apply"))
	cmd.Flags().StringVar(&p.HostFilter, "host", "all", trText(cfg, "cli.flag.host_all"))
	cmd.Flags().StringVar(&p.HostsFlag, "hosts", "", trText(cfg, "cli.flag.init.hosts"))
	cmd.Flags().StringVar(&p.ReplaceHostsFlag, "replace-hosts", "", trText(cfg, "cli.flag.init.replace_hosts"))
	cmd.Flags().StringVar(&p.Preset, "preset", "", trText(cfg, "cli.flag.preset"))
	cmd.Flags().StringVar(&p.Theme, "theme", "", trText(cfg, "cli.flag.theme"))
	cmd.Flags().StringVar(&p.PathStyle, "path-style", "", trText(cfg, "cli.flag.path_style"))
	cmd.Flags().StringVar(&p.Locale, "locale", "", trText(cfg, "cli.flag.locale"))
	cmd.Flags().StringVar(&p.HUDLocale, "hud-locale", "", trText(cfg, "cli.flag.hud_locale"))
	cmd.Flags().StringVar(&p.Icons, "icons", "", trText(cfg, "cli.flag.icons"))
	cmd.Flags().StringVar(&p.ValueFormat, "value-format", "", trText(cfg, "cli.flag.value_format"))
	cmd.Flags().StringVar(&p.BarStyle, "bar-style", "", trText(cfg, "cli.flag.bar_style"))
	cmd.Flags().StringVar(&p.Currency, "currency", "", trText(cfg, "cli.flag.currency"))
	cmd.Flags().StringVar(&p.PackageDir, "package-dir", "", trText(cfg, "cli.flag.package_dir"))
	cmd.Flags().BoolVar(&p.NoInstallBin, "no-install-binary", false, trText(cfg, "cli.flag.init.no_install_binary"))
	cmd.Flags().BoolVar(&p.NoModifyPath, "no-modify-path", false, trText(cfg, "cli.flag.no_modify_path"))
	cmd.Flags().BoolVar(&p.NoSkill, "no-skill", false, trText(cfg, "cli.flag.no_skill"))
	cmd.Flags().StringVar(&p.ExpectedSHA, "expected-sha256", "", trText(cfg, "cli.flag.expected_sha256"))
	cmd.Flags().StringVar(&p.CWDFlag, "cwd", "", trText(cfg, "cli.flag.cwd"))
	cmd.Flags().BoolVar(&p.AsJSON, "json", false, trText(cfg, "cli.flag.json"))
	return cmd
}

func newWireCmd(r *Runner, cfg *cobraRunConfig) *cobra.Command {
	var host, pkgDir string
	var replace, noSkill bool
	cmd := &cobra.Command{
		Use:     "wire",
		GroupID: "lifecycle",
		Short:   trText(cfg, "cli.help.cmd.wire"),
		Args:    cobra.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error {
			cfg.ExitCode = r.execWire(c.Context(), host, pkgDir, replace, noSkill, cfg.Verbose, cfg.Locale, cfg.Tr, cfg.Stdout, cfg.Stderr, cfg.Env)
			return nil
		},
	}
	cmd.Flags().SortFlags = false
	cmd.Flags().StringVar(&host, "host", "", trText(cfg, "cli.flag.host"))
	cmd.Flags().StringVar(&pkgDir, "package-dir", "", trText(cfg, "cli.flag.package_dir"))
	cmd.Flags().BoolVar(&replace, "replace", false, trText(cfg, "cli.flag.wire.replace"))
	cmd.Flags().BoolVar(&noSkill, "no-skill", false, trText(cfg, "cli.flag.no_skill"))
	return cmd
}

func newUnwireCmd(r *Runner, cfg *cobraRunConfig) *cobra.Command {
	var host string
	cmd := &cobra.Command{
		Use:     "unwire",
		GroupID: "lifecycle",
		Short:   trText(cfg, "cli.help.cmd.unwire"),
		Args:    cobra.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error {
			cfg.ExitCode = r.execUnwire(c.Context(), host, cfg.Verbose, cfg.Locale, cfg.Tr, cfg.Stdout, cfg.Stderr, cfg.Env)
			return nil
		},
	}
	cmd.Flags().SortFlags = false
	cmd.Flags().StringVar(&host, "host", "", trText(cfg, "cli.flag.host"))
	return cmd
}

func newPathCmd(r *Runner, cfg *cobraRunConfig) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "path",
		GroupID: "lifecycle",
		Short:   trText(cfg, "cli.help.cmd.path"),
	}
	cmd.Flags().SortFlags = false

	var statusJSON bool
	statusCmd := &cobra.Command{
		Use:   "status",
		Short: trText(cfg, "cli.help.cmd.path.status"),
		Args:  cobra.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error {
			cfg.ExitCode = r.execPath(c.Context(), "status", false, statusJSON, cfg.Verbose, cfg.Locale, cfg.Tr, cfg.Stdout, cfg.Stderr, cfg.Env)
			return nil
		},
	}
	statusCmd.Flags().SortFlags = false
	statusCmd.Flags().BoolVar(&statusJSON, "json", false, trText(cfg, "cli.flag.json"))

	var installNoModify, installJSON bool
	installCmd := &cobra.Command{
		Use:   "install",
		Short: trText(cfg, "cli.help.cmd.path.install"),
		Args:  cobra.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error {
			cfg.ExitCode = r.execPath(c.Context(), "install", installNoModify, installJSON, cfg.Verbose, cfg.Locale, cfg.Tr, cfg.Stdout, cfg.Stderr, cfg.Env)
			return nil
		},
	}
	installCmd.Flags().SortFlags = false
	installCmd.Flags().BoolVar(&installNoModify, "no-modify-path", false, trText(cfg, "cli.flag.no_modify_path"))
	installCmd.Flags().BoolVar(&installJSON, "json", false, trText(cfg, "cli.flag.json"))

	var uninstallJSON bool
	uninstallCmd := &cobra.Command{
		Use:   "uninstall",
		Short: trText(cfg, "cli.help.cmd.path.uninstall"),
		Args:  cobra.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error {
			cfg.ExitCode = r.execPath(c.Context(), "uninstall", false, uninstallJSON, cfg.Verbose, cfg.Locale, cfg.Tr, cfg.Stdout, cfg.Stderr, cfg.Env)
			return nil
		},
	}
	uninstallCmd.Flags().SortFlags = false
	uninstallCmd.Flags().BoolVar(&uninstallJSON, "json", false, trText(cfg, "cli.flag.json"))

	cmd.AddCommand(statusCmd, installCmd, uninstallCmd)
	return cmd
}

func newSyncCmd(r *Runner, cfg *cobraRunConfig) *cobra.Command {
	var target, scope, cfgPath, cwdFlag, hostFlag string
	var force, background, asJSON, offline bool
	cmd := &cobra.Command{
		Use:     "sync",
		GroupID: "lifecycle",
		Short:   trText(cfg, "cli.help.cmd.sync"),
		Args:    cobra.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error {
			cwd := resolvePFlagCWD(c.Flags(), cwdFlag, cfg.Env)
			cfg.ExitCode = r.execSync(c.Context(), syncCmdParams{
				Target:     target,
				Scope:      scope,
				ConfigPath: cfgPath,
				CWD:        cwd,
				Host:       hostFlag,
				Force:      force,
				Background: background,
				AsJSON:     asJSON,
				Offline:    offline,
				Verbose:    cfg.Verbose,
				Locale:     cfg.Locale,
				Tr:         cfg.Tr,
			}, cfg.Stdout, cfg.Stderr, cfg.Env)
			return nil
		},
	}
	cmd.Flags().SortFlags = false
	cmd.Flags().StringVar(&target, "target", "all", trText(cfg, "cli.flag.sync.target"))
	cmd.Flags().StringVar(&scope, "scope", "", trText(cfg, "cli.flag.sync.scope"))
	cmd.Flags().StringVar(&cfgPath, "config", "", trText(cfg, "cli.flag.config"))
	cmd.Flags().StringVar(&cwdFlag, "cwd", "", trText(cfg, "cli.flag.cwd"))
	cmd.Flags().StringVar(&hostFlag, "host", "", trText(cfg, "cli.flag.host"))
	cmd.Flags().BoolVar(&force, "force", false, trText(cfg, "cli.flag.sync.force"))
	cmd.Flags().BoolVar(&offline, "offline", false, trText(cfg, "cli.flag.offline"))
	cmd.Flags().BoolVar(&asJSON, "json", false, trText(cfg, "cli.flag.json"))
	cmd.Flags().BoolVar(&background, "background", false, "internal background mode")
	_ = cmd.Flags().MarkHidden("background")
	return cmd
}

func newUninstallCmd(r *Runner, cfg *cobraRunConfig) *cobra.Command {
	var p uninstallCmdParams
	cmd := &cobra.Command{
		Use:     "uninstall",
		GroupID: "lifecycle",
		Short:   trText(cfg, "cli.help.cmd.uninstall"),
		Args:    cobra.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error {
			fs := c.Flags()
			p.CWD = resolvePFlagCWD(fs, p.CWDFlag, cfg.Env)
			p.HostsChanged = fs.Changed("hosts")
			p.PurgeChanged = fs.Changed("purge")
			p.PurgeExplicit = fs.Changed("purge-cache") || fs.Changed("purge-config") ||
				fs.Changed("purge-pi-package") || fs.Changed("purge-binary") || fs.Changed("purge")
			p.Verbose = cfg.Verbose
			p.CLILocale = cfg.Locale
			p.Tr = cfg.Tr
			cfg.ExitCode = r.execUninstall(c.Context(), p, cfg.Stdout, cfg.Stderr, cfg.Env)
			return nil
		},
	}
	cmd.Flags().SortFlags = false
	cmd.Flags().BoolVar(&p.Plan, "plan", false, trText(cfg, "cli.flag.uninstall.plan"))
	cmd.Flags().BoolVar(&p.Apply, "apply", false, trText(cfg, "cli.flag.uninstall.apply"))
	cmd.Flags().StringVar(&p.HostsFlag, "hosts", "", trText(cfg, "cli.flag.uninstall.hosts"))
	cmd.Flags().BoolVar(&p.PurgeCache, "purge-cache", false, trText(cfg, "cli.flag.uninstall.purge_cache"))
	cmd.Flags().BoolVar(&p.PurgeConfig, "purge-config", false, trText(cfg, "cli.flag.uninstall.purge_config"))
	cmd.Flags().BoolVar(&p.PurgePiPkg, "purge-pi-package", false, trText(cfg, "cli.flag.uninstall.purge_pi_package"))
	cmd.Flags().BoolVar(&p.PurgeBinary, "purge-binary", false, trText(cfg, "cli.flag.uninstall.purge_binary"))
	cmd.Flags().StringVar(&p.PurgeMode, "purge", "", trText(cfg, "cli.flag.uninstall.purge"))
	cmd.Flags().BoolVar(&p.ConfirmPurge, "confirm-purge", false, trText(cfg, "cli.flag.uninstall.confirm_purge"))
	cmd.Flags().BoolVar(&p.Resume, "resume", false, trText(cfg, "cli.flag.uninstall.resume"))
	cmd.Flags().StringVar(&p.ExpectedRunID, "expected-run-id", "", trText(cfg, "cli.flag.uninstall.expected_run_id"))
	cmd.Flags().StringVar(&p.CWDFlag, "cwd", "", trText(cfg, "cli.flag.cwd"))
	cmd.Flags().BoolVar(&p.AsJSON, "json", false, trText(cfg, "cli.flag.json"))
	return cmd
}

func newVersionCmd(cfg *cobraRunConfig) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "version",
		Short: trText(cfg, "cli.help.cmd.version"),
		Args:  cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			if cfg.Stdout != nil {
				_, _ = fmt.Fprintf(cfg.Stdout, "agent-hud %s\n", Version)
			}
			cfg.ExitCode = 0
			return nil
		},
	}
	cmd.Flags().SortFlags = false
	return cmd
}

func newCompletionCmd(cfg *cobraRunConfig) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "completion",
		Short: trText(cfg, "cli.help.cmd.completion"),
		Args: func(_ *cobra.Command, args []string) error {
			if len(args) > 0 {
				return fmt.Errorf("unknown completion shell: %s (expected bash, zsh, fish, or powershell)", strings.TrimSpace(args[0]))
			}
			return nil
		},
		RunE: func(c *cobra.Command, _ []string) error {
			cfg.ExitCode = 0
			return c.Help()
		},
	}
	cmd.Flags().SortFlags = false

	noDescLabel := trText(cfg, "cli.flag.no_descriptions")

	var bashNoDesc bool
	bashCmd := &cobra.Command{
		Use:   "bash",
		Short: trText(cfg, "cli.help.cmd.completion.bash"),
		Args:  cobra.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error {
			if err := c.Root().GenBashCompletionV2(safeWriter(cfg.Stdout), !bashNoDesc); err != nil {
				cfg.ExitCode = 1
				return nil
			}
			cfg.ExitCode = 0
			return nil
		},
	}
	bashCmd.Flags().SortFlags = false
	bashCmd.Flags().BoolVar(&bashNoDesc, "no-descriptions", false, noDescLabel)

	var zshNoDesc bool
	zshCmd := &cobra.Command{
		Use:   "zsh",
		Short: trText(cfg, "cli.help.cmd.completion.zsh"),
		Args:  cobra.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error {
			var err error
			if zshNoDesc {
				err = c.Root().GenZshCompletionNoDesc(safeWriter(cfg.Stdout))
			} else {
				err = c.Root().GenZshCompletion(safeWriter(cfg.Stdout))
			}
			if err != nil {
				cfg.ExitCode = 1
				return nil
			}
			cfg.ExitCode = 0
			return nil
		},
	}
	zshCmd.Flags().SortFlags = false
	zshCmd.Flags().BoolVar(&zshNoDesc, "no-descriptions", false, noDescLabel)

	var fishNoDesc bool
	fishCmd := &cobra.Command{
		Use:   "fish",
		Short: trText(cfg, "cli.help.cmd.completion.fish"),
		Args:  cobra.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error {
			if err := c.Root().GenFishCompletion(safeWriter(cfg.Stdout), !fishNoDesc); err != nil {
				cfg.ExitCode = 1
				return nil
			}
			cfg.ExitCode = 0
			return nil
		},
	}
	fishCmd.Flags().SortFlags = false
	fishCmd.Flags().BoolVar(&fishNoDesc, "no-descriptions", false, noDescLabel)

	var psNoDesc bool
	psCmd := &cobra.Command{
		Use:   "powershell",
		Short: trText(cfg, "cli.help.cmd.completion.powershell"),
		Args:  cobra.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error {
			var err error
			if psNoDesc {
				err = c.Root().GenPowerShellCompletion(safeWriter(cfg.Stdout))
			} else {
				err = c.Root().GenPowerShellCompletionWithDesc(safeWriter(cfg.Stdout))
			}
			if err != nil {
				cfg.ExitCode = 1
				return nil
			}
			cfg.ExitCode = 0
			return nil
		},
	}
	psCmd.Flags().SortFlags = false
	psCmd.Flags().BoolVar(&psNoDesc, "no-descriptions", false, noDescLabel)

	cmd.AddCommand(bashCmd, zshCmd, fishCmd, psCmd)
	return cmd
}
