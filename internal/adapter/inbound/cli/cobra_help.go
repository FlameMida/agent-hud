package cli

import (
	"fmt"
	"io"
	"os"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/term"
	"github.com/rivo/uniseg"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/FlameMida/agent-hud/internal/domain/layout"
	"github.com/FlameMida/agent-hud/internal/port"
)

// ttyWriter allows unit tests to inject per-stream TTY capability independently
// for stdout and stderr without changing production Deps signatures.
type ttyWriter interface {
	IsTTY() bool
}

func isStreamTTY(w io.Writer) bool {
	if w == nil {
		return false
	}
	if tw, ok := w.(ttyWriter); ok {
		return tw.IsTTY()
	}
	if f, ok := w.(*os.File); ok && f != nil {
		return term.IsTerminal(f.Fd())
	}
	return false
}

// streamSupportsColor checks per-stream TTY capability and respects NO_COLOR != ""
// (empty NO_COLOR="" permits coloring per no-color.org) and TERM=dumb.
func streamSupportsColor(w io.Writer, env map[string]string) bool {
	if !isStreamTTY(w) {
		return false
	}
	if env != nil {
		if env["NO_COLOR"] != "" {
			return false
		}
		if strings.EqualFold(strings.TrimSpace(env["TERM"]), "dumb") {
			return false
		}
	}
	return true
}

type helpStylePalette struct {
	color   bool
	bold    lipgloss.Style
	badge   lipgloss.Style
	accent  lipgloss.Style
	cyan    lipgloss.Style
	muted   lipgloss.Style
	crit    lipgloss.Style
}

func newHelpStylePalette(w io.Writer, env map[string]string) helpStylePalette {
	c := streamSupportsColor(w, env)
	if !c {
		return helpStylePalette{color: false}
	}
	return helpStylePalette{
		color:  true,
		bold:   lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("#e6ebf5")),
		badge:  lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("#7aa2f7")).Background(lipgloss.Color("#223454")).Padding(0, 1),
		accent: lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("#7aa2f7")),
		cyan:   lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("#7dcfff")),
		muted:  lipgloss.NewStyle().Foreground(lipgloss.Color("#7982a9")),
		crit:   lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("#f7768e")),
	}
}

func (p helpStylePalette) render(st lipgloss.Style, s string) string {
	if !p.color {
		return s
	}
	return st.Render(s)
}

func displayWidth(s string) int {
	return uniseg.StringWidth(s)
}

func padRightDisplay(s string, targetWidth int) string {
	w := displayWidth(s)
	if w >= targetWidth {
		return s
	}
	return s + strings.Repeat(" ", targetWidth-w)
}

func newLocalizedHelpCmd(cfg *cobraRunConfig) *cobra.Command {
	t := func(key string) string {
		if cfg.Tr != nil {
			return cfg.Tr.Text(cfg.Locale, key, nil)
		}
		return key
	}
	return &cobra.Command{
		Use:   "help [command]",
		Short: t("cli.help.cmd.help"),
		RunE: func(c *cobra.Command, args []string) error {
			target, extra, err := c.Root().Find(args)
			if err != nil || target == nil {
				if err != nil {
					return err
				}
				return fmt.Errorf("unknown help topic: %s", strings.Join(args, " "))
			}
			if len(extra) > 0 {
				return fmt.Errorf("unknown help topic: %s", strings.Join(extra, " "))
			}
			cfg.ExitCode = 0
			return target.Help()
		},
	}
}

func configureLocalizedHelp(root *cobra.Command, cfg *cobraRunConfig) {
	helpUsage := "Show help information"
	if cfg.Tr != nil {
		helpUsage = cfg.Tr.Text(cfg.Locale, "cli.flag.help", nil)
	}
	attachStrictHelpRecursively(root, helpUsage)

	helpFn := func(cmd *cobra.Command, _ []string) {
		renderLocalizedHelp(cmd, cfg)
	}
	usageFn := func(cmd *cobra.Command) error {
		renderLocalizedHelp(cmd, cfg)
		return nil
	}
	root.SetHelpFunc(helpFn)
	root.SetUsageFunc(usageFn)
}

func attachStrictHelpRecursively(cmd *cobra.Command, helpUsage string) {
	cmd.Flags().SortFlags = false
	if cmd.Flags().Lookup("help") == nil {
		hv := &strictHelpValue{}
		f := cmd.Flags().VarPF(hv, "help", "h", helpUsage)
		f.NoOptDefVal = "true"
		f.DefValue = "false"
	}
	for _, sub := range cmd.Commands() {
		attachStrictHelpRecursively(sub, helpUsage)
	}
}

type flagRow struct {
	spec  string
	usage string
}

func formatFlagSpec(f *pflag.Flag) string {
	var b strings.Builder
	if f.Shorthand != "" && f.ShorthandDeprecated == "" {
		b.WriteString("-")
		b.WriteString(f.Shorthand)
		b.WriteString(", --")
		b.WriteString(f.Name)
	} else {
		b.WriteString("    --")
		b.WriteString(f.Name)
	}
	varname, _ := pflag.UnquoteUsage(f)
	if varname != "" {
		b.WriteString(" ")
		b.WriteString(varname)
	}
	return b.String()
}

func collectVisibleFlags(fs *pflag.FlagSet) []flagRow {
	if fs == nil {
		return nil
	}
	var rows []flagRow
	var helpRow *flagRow
	fs.VisitAll(func(f *pflag.Flag) {
		if f.Hidden {
			return
		}
		row := flagRow{
			spec:  formatFlagSpec(f),
			usage: f.Usage,
		}
		if f.Name == "help" {
			helpRow = &row
			return
		}
		rows = append(rows, row)
	})
	if helpRow != nil {
		rows = append(rows, *helpRow)
	}
	return rows
}

func maxFlagSpecWidth(rowSets ...[]flagRow) int {
	maxW := 0
	for _, rows := range rowSets {
		for _, row := range rows {
			if w := displayWidth(row.spec); w > maxW {
				maxW = w
			}
		}
	}
	return maxW
}

func renderFlagSection(b *strings.Builder, pal helpStylePalette, title string, rows []flagRow, sharedMaxW int) {
	if len(rows) == 0 {
		return
	}
	b.WriteString("\n")
	b.WriteString(pal.render(pal.accent, title))
	b.WriteString("\n")

	maxW := sharedMaxW
	if maxW == 0 {
		maxW = maxFlagSpecWidth(rows)
	}
	colW := maxW + 3
	for _, row := range rows {
		b.WriteString("  ")
		b.WriteString(pal.render(pal.cyan, row.spec))
		pad := colW - displayWidth(row.spec)
		if pad < 2 {
			pad = 2
		}
		b.WriteString(strings.Repeat(" ", pad))
		b.WriteString(row.usage)
		b.WriteString("\n")
	}
}

func renderCommandList(b *strings.Builder, pal helpStylePalette, title string, cmds []*cobra.Command, colW int) {
	if len(cmds) == 0 {
		return
	}
	b.WriteString("\n")
	b.WriteString(pal.render(pal.accent, title))
	b.WriteString("\n")
	for _, sub := range cmds {
		b.WriteString("  ")
		b.WriteString(pal.render(pal.cyan, sub.Name()))
		pad := colW - displayWidth(sub.Name())
		if pad < 2 {
			pad = 2
		}
		b.WriteString(strings.Repeat(" ", pad))
		b.WriteString(sub.Short)
		b.WriteString("\n")
	}
}

func orderCommandsByName(cmds []*cobra.Command, preferred []string) []*cobra.Command {
	if len(preferred) == 0 {
		return cmds
	}
	byName := make(map[string]*cobra.Command, len(cmds))
	for _, c := range cmds {
		byName[c.Name()] = c
	}
	used := make(map[string]bool, len(cmds))
	out := make([]*cobra.Command, 0, len(cmds))
	for _, name := range preferred {
		if c, ok := byName[name]; ok {
			out = append(out, c)
			used[name] = true
		}
	}
	for _, c := range cmds {
		if !used[c.Name()] {
			out = append(out, c)
		}
	}
	return out
}

func preferredSubcommandOrder(parentPath string, groupID string) []string {
	switch parentPath {
	case "agent-hud":
		switch groupID {
		case "core":
			return []string{"setup", "config", "inspect", "preview", "doctor", "update"}
		case "lifecycle":
			return []string{"init", "wire", "unwire", "path", "sync", "uninstall"}
		default:
			return []string{"version", "completion", "help"}
		}
	case "agent-hud config":
		return []string{"inspect", "apply", "themes", "preview", "get", "set", "unset", "undo", "reset", "schema"}
	case "agent-hud path":
		return []string{"status", "install", "uninstall"}
	case "agent-hud completion":
		return []string{"bash", "zsh", "fish", "powershell"}
	default:
		return nil
	}
}

func isAvailableForHelp(sub *cobra.Command) bool {
	if sub == nil || sub.Hidden {
		return false
	}
	return sub.IsAvailableCommand() || sub.Name() == "help"
}

func renderLocalizedHelp(cmd *cobra.Command, cfg *cobraRunConfig) {
	if cfg.Stdout == nil {
		return
	}
	t := func(key string, data map[string]any) string {
		if cfg.Tr != nil {
			return cfg.Tr.Text(cfg.Locale, key, data)
		}
		return key
	}

	pal := newHelpStylePalette(cfg.Stdout, cfg.Env)
	var b strings.Builder

	if cmd == cmd.Root() {
		ver := Version
		if !strings.HasPrefix(ver, "v") {
			ver = "v" + ver
		}
		b.WriteString(pal.render(pal.bold, "agent-hud"))
		b.WriteString(" ")
		b.WriteString(pal.render(pal.badge, ver))
		b.WriteString(" ")
		b.WriteString(pal.render(pal.muted, "— "+t("cli.help.tagline", nil)))
		b.WriteString("\n")

		// Usage
		b.WriteString("\n")
		b.WriteString(pal.render(pal.accent, t("cli.help.usage", nil)))
		b.WriteString("\n")
		b.WriteString("  agent-hud [command] [flags]\n")

		// Compute uniform command column width across all root groups.
		maxNameW := 0
		for _, sub := range cmd.Commands() {
			if isAvailableForHelp(sub) {
				if w := displayWidth(sub.Name()); w > maxNameW {
					maxNameW = w
				}
			}
		}
		colW := maxNameW + 3

		// Grouped commands
		for _, grp := range cmd.Groups() {
			var grpCmds []*cobra.Command
			for _, sub := range cmd.Commands() {
				if isAvailableForHelp(sub) && sub.GroupID == grp.ID {
					grpCmds = append(grpCmds, sub)
				}
			}
			grpCmds = orderCommandsByName(grpCmds, preferredSubcommandOrder("agent-hud", grp.ID))
			renderCommandList(&b, pal, grp.Title, grpCmds, colW)
		}
		// Ungrouped commands (Additional Commands)
		var otherCmds []*cobra.Command
		for _, sub := range cmd.Commands() {
			if isAvailableForHelp(sub) && sub.GroupID == "" {
				otherCmds = append(otherCmds, sub)
			}
		}
		otherCmds = orderCommandsByName(otherCmds, preferredSubcommandOrder("agent-hud", ""))
		renderCommandList(&b, pal, t("cli.help.group.other", nil), otherCmds, colW)

		// Global Flags + documented root shortcuts (-p/--popup, -v/--version)
		rows := []flagRow{
			{spec: "-p, --popup", usage: t("cli.flag.popup", nil)},
			{spec: "-v, --version", usage: t("cli.flag.version", nil)},
		}
		// Append actual visible root flags (--verbose, -h/--help) from Cobra FlagSet.
		rows = append(rows, collectVisibleFlags(cmd.NonInheritedFlags())...)
		renderFlagSection(&b, pal, t("cli.help.global_flags", nil), rows, 0)

		b.WriteString("\n")
		b.WriteString(pal.render(pal.muted, t("cli.help.more_info", map[string]any{"Cmd": "agent-hud"})))
		b.WriteString("\n")
		_, _ = io.WriteString(cfg.Stdout, b.String())
		return
	}

	// Subcommand help
	desc := strings.TrimSpace(cmd.Long)
	if desc == "" {
		desc = strings.TrimSpace(cmd.Short)
	}
	if desc != "" {
		b.WriteString(desc)
		b.WriteString("\n")
	}

	// Usage
	b.WriteString("\n")
	b.WriteString(pal.render(pal.accent, t("cli.help.usage", nil)))
	b.WriteString("\n")
	if cmd.Runnable() {
		b.WriteString("  ")
		b.WriteString(cmd.UseLine())
		b.WriteString("\n")
	}
	if cmd.HasAvailableSubCommands() {
		b.WriteString("  ")
		b.WriteString(cmd.CommandPath())
		b.WriteString(" [command]\n")
	}

	// Subcommands
	if cmd.HasAvailableSubCommands() {
		var subs []*cobra.Command
		maxNameW := 0
		for _, sub := range cmd.Commands() {
			if isAvailableForHelp(sub) {
				subs = append(subs, sub)
				if w := displayWidth(sub.Name()); w > maxNameW {
					maxNameW = w
				}
			}
		}
		subs = orderCommandsByName(subs, preferredSubcommandOrder(cmd.CommandPath(), ""))
		renderCommandList(&b, pal, t("cli.help.available_commands", nil), subs, maxNameW+3)
	}

	// Local Flags & Inherited (Global) Flags share column width for crisp alignment.
	localRows := collectVisibleFlags(cmd.NonInheritedFlags())
	inheritedRows := collectVisibleFlags(cmd.InheritedFlags())
	sharedW := maxFlagSpecWidth(localRows, inheritedRows)
	renderFlagSection(&b, pal, t("cli.help.flags", nil), localRows, sharedW)
	renderFlagSection(&b, pal, t("cli.help.global_flags", nil), inheritedRows, sharedW)

	if cmd.HasAvailableSubCommands() {
		b.WriteString("\n")
		b.WriteString(pal.render(pal.muted, t("cli.help.more_info", map[string]any{"Cmd": cmd.CommandPath()})))
		b.WriteString("\n")
	}

	_, _ = io.WriteString(cfg.Stdout, b.String())
}

func renderFrameworkError(stderr io.Writer, env map[string]string, tr port.Translator, loc string, cmdPath string, err error) {
	if stderr == nil || err == nil {
		return
	}
	t := func(key string, data map[string]any) string {
		if tr != nil {
			return tr.Text(loc, key, data)
		}
		return key
	}
	pal := newHelpStylePalette(stderr, env)
	label := t("cli.err.invalid_args", nil)
	prefix := pal.render(pal.crit, "✗ "+label)
	sep := " "
	if strings.HasSuffix(label, "：") {
		sep = ""
	}
	msg := layout.RedactText(err.Error())
	hint := pal.render(pal.muted, "  "+t("cli.err.run_help_hint", map[string]any{"Cmd": cmdPath}))
	_, _ = fmt.Fprintf(stderr, "%s%s%s\n%s\n", prefix, sep, msg, hint)
}
