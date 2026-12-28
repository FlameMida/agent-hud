package tui

import (
	"image/color"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/rivo/uniseg"

	"github.com/FlameMida/agent-hud/internal/port"
)

// Deps bundles application-layer ports consumed by TUI models.
type Deps struct {
	Version    string
	Binary     port.BinaryInstaller
	Path       port.PathConfigurator
	Config     port.ConfigUseCase
	Preview    port.PreviewUseCase
	Doctor     port.DoctorUseCase
	Wire       port.WireUseCase
	Inspect    port.InspectUseCase
	Translator port.Translator
}

// BuiltInModules lists all built-in HUD segment IDs in canonical order.
var BuiltInModules = []string{
	"status", "model", "context", "project", "git",
	"duration", "cost", "quota", "quota:primary", "quota:secondary",
	"cache", "tokens", "speed", "tools", "agents", "tasks",
	"mcp", "sandbox", "environment", "session", "memory",
}

// ColorSlots lists all 10 semantic color slot names in canonical order.
var ColorSlots = []string{
	"ok", "warn", "critical", "model", "project",
	"git", "muted", "accent", "separator", "number",
}

// SupportedHosts lists all 4 supported Agent CLI host IDs.
var SupportedHosts = []string{"claude", "agy", "pi", "codex"}

// PresetOptions lists all 4 layout presets.
var PresetOptions = []string{"full", "compact", "minimal", "zen"}

// LocaleOptions lists all selectable UI locale options.
var LocaleOptions = []string{"auto", "en", "zh-CN", "zh-TW", "ja", "ko"}

// HUDLocaleOptions lists all selectable HUD short-label locale options.
var HUDLocaleOptions = []string{"inherit", "en", "zh-CN", "zh-TW", "ja", "ko"}

// MetricScopes lists global default plus the 4 ratio modules supporting per-module overrides.
var MetricScopes = []string{"default", "context", "quota", "cache", "memory"}

// ValueFormatOptions lists orthogonal metric numeric display formats.
var ValueFormatOptions = []string{"percent", "fraction", "both", "none"}

// BarStyleOptions lists orthogonal progress bar styles.
var BarStyleOptions = []string{"bar", "blocks", "squares", "none"}

// IconOptions lists supported icon sets.
var IconOptions = []string{"unicode", "nerd", "ascii"}

// AlignModeOptions lists supported row alignment modes.
var AlignModeOptions = []string{"between", "flow"}

// PathStyleOptions lists supported project path formatting styles.
var PathStyleOptions = []string{"basename", "tail", "fish", "full"}

// CurrencyOptions lists supported offline cost currencies.
var CurrencyOptions = []string{"$", "¥", "both"}

// SeparatorPresets lists common segment separator choices.
var SeparatorPresets = []string{"  ", " │ ", " · ", " / ", " | "}

// ColorPresets lists quick ANSI/hex choices for color slot cycling.
var ColorPresets = []string{
	"bright_green", "bright_yellow", "bright_red", "bright_blue",
	"cyan", "magenta", "248", "242", "bright_black", "bright_cyan", "bright_white",
	"#7aa2f7", "#9ece6a", "#e0af68", "#f7768e", "#bb9af7", "#7dcfff",
}

// ThemeStyles holds Lip Gloss v2 styles for Config Studio, Setup Wizard, and Inspect Popup.
type ThemeStyles struct {
	NoColor       bool
	HeaderBar     lipgloss.Style
	Title         lipgloss.Style
	BadgeGlobal   lipgloss.Style
	BadgeProject  lipgloss.Style
	BadgeDirty    lipgloss.Style
	BadgeSaved    lipgloss.Style
	BadgeAccent   lipgloss.Style
	PreviewBox    lipgloss.Style
	PreviewNarrow lipgloss.Style
	NavRail       lipgloss.Style
	NavItem       lipgloss.Style
	NavActive     lipgloss.Style
	SecTitle      lipgloss.Style
	SecDesc       lipgloss.Style
	FieldLabel    lipgloss.Style
	FieldLabelFoc lipgloss.Style
	FieldProp     lipgloss.Style
	Chip          lipgloss.Style
	ChipActive    lipgloss.Style
	ChipLocked    lipgloss.Style
	ChipRight     lipgloss.Style
	ActionBar     lipgloss.Style
	RowCard       lipgloss.Style
	RowCardActive lipgloss.Style
	PaletteBox    lipgloss.Style
	LockBanner    lipgloss.Style
	ToastOK       lipgloss.Style
	ToastErr      lipgloss.Style
	Footer        lipgloss.Style
	ModalBox      lipgloss.Style
	ModalTitle    lipgloss.Style
	Muted         lipgloss.Style
	Warn          lipgloss.Style
	Critical      lipgloss.Style
	OK            lipgloss.Style
	Accent        lipgloss.Style
}

// NewThemeStyles constructs TUI styles honoring NO_COLOR and TERM=dumb.
func NewThemeStyles(env map[string]string) ThemeStyles {
	noColor := env != nil && (env["NO_COLOR"] != "" || strings.EqualFold(env["TERM"], "dumb"))
	if noColor {
		plain := lipgloss.NewStyle()
		bold := lipgloss.NewStyle().Bold(true)
		bordered := lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).Padding(0, 1)
		return ThemeStyles{
			NoColor:       true,
			HeaderBar:     bold,
			Title:         bold,
			BadgeGlobal:   plain,
			BadgeProject:  bold,
			BadgeDirty:    bold,
			BadgeSaved:    plain,
			BadgeAccent:   bold,
			PreviewBox:    bordered,
			PreviewNarrow: bordered,
			NavRail:       lipgloss.NewStyle().Border(lipgloss.NormalBorder(), false, true, false, false).PaddingRight(1),
			NavItem:       plain,
			NavActive:     bold.Reverse(true),
			SecTitle:      bold,
			SecDesc:       plain,
			FieldLabel:    bold,
			FieldLabelFoc: bold.Underline(true),
			FieldProp:     plain,
			Chip:          plain,
			ChipActive:    bold.Reverse(true),
			ChipLocked:    plain,
			ChipRight:     plain,
			ActionBar:     bordered,
			RowCard:       bordered,
			RowCardActive: bordered.Bold(true),
			PaletteBox:    bordered,
			LockBanner:    bordered.Bold(true),
			ToastOK:       bold,
			ToastErr:      bold,
			Footer:        plain,
			ModalBox:      bordered,
			ModalTitle:    bold,
			Muted:         plain,
			Warn:          bold,
			Critical:      bold,
			OK:            bold,
			Accent:        bold,
		}
	}

	cAccent := lipgloss.Color("#7aa2f7")
	cCyan := lipgloss.Color("#7dcfff")
	cOK := lipgloss.Color("#9ece6a")
	cWarn := lipgloss.Color("#e0af68")
	cCrit := lipgloss.Color("#f7768e")
	cPurple := lipgloss.Color("#bb9af7")
	cMuted := lipgloss.Color("#7982a9")
	cProp := lipgloss.Color("#6c789e")
	cBorder := lipgloss.Color("#2c3449")
	cText := lipgloss.Color("#e6ebf5")
	cSurf := lipgloss.Color("#1a1f2c")
	cActiveBg := lipgloss.Color("#243352")

	return ThemeStyles{
		NoColor:       false,
		HeaderBar:     lipgloss.NewStyle().Background(cSurf).Foreground(cText).Padding(0, 1),
		Title:         lipgloss.NewStyle().Bold(true).Foreground(cText),
		BadgeGlobal:   lipgloss.NewStyle().Background(lipgloss.Color("#223454")).Foreground(cAccent).Bold(true).Padding(0, 1),
		BadgeProject:  lipgloss.NewStyle().Background(lipgloss.Color("#3b2d4f")).Foreground(cPurple).Bold(true).Padding(0, 1),
		BadgeDirty:    lipgloss.NewStyle().Background(lipgloss.Color("#4a3719")).Foreground(cWarn).Bold(true).Padding(0, 1),
		BadgeSaved:    lipgloss.NewStyle().Background(lipgloss.Color("#1d3627")).Foreground(cOK).Bold(true).Padding(0, 1),
		BadgeAccent:   lipgloss.NewStyle().Background(lipgloss.Color("#1e3b38")).Foreground(cCyan).Bold(true).Padding(0, 1),
		PreviewBox:    lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(cBorder).Padding(0, 1),
		PreviewNarrow: lipgloss.NewStyle().Border(lipgloss.NormalBorder()).BorderForeground(lipgloss.Color("#3c4766")).Padding(0, 1),
		NavRail:       lipgloss.NewStyle().Border(lipgloss.NormalBorder(), false, true, false, false).BorderForeground(cBorder).PaddingRight(1),
		NavItem:       lipgloss.NewStyle().Foreground(lipgloss.Color("#9aa5ce")).Padding(0, 1),
		NavActive:     lipgloss.NewStyle().Background(cActiveBg).Foreground(cCyan).Bold(true).Padding(0, 1),
		SecTitle:      lipgloss.NewStyle().Bold(true).Foreground(cText),
		SecDesc:       lipgloss.NewStyle().Foreground(cMuted),
		FieldLabel:    lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("#dce4ff")),
		FieldLabelFoc: lipgloss.NewStyle().Bold(true).Foreground(cCyan),
		FieldProp:     lipgloss.NewStyle().Foreground(cProp),
		Chip:          lipgloss.NewStyle().Background(lipgloss.Color("#191e2b")).Foreground(lipgloss.Color("#9aa5ce")).Padding(0, 1),
		ChipActive:    lipgloss.NewStyle().Background(lipgloss.Color("#2b4273")).Foreground(lipgloss.Color("#ffffff")).Bold(true).Padding(0, 1),
		ChipLocked:    lipgloss.NewStyle().Background(lipgloss.Color("#161a24")).Foreground(lipgloss.Color("#5e6887")).Padding(0, 1),
		ChipRight:     lipgloss.NewStyle().Background(lipgloss.Color("#262140")).Foreground(cPurple).Padding(0, 1),
		ActionBar:     lipgloss.NewStyle().Background(lipgloss.Color("#1c2740")).Foreground(cCyan).Bold(true).Border(lipgloss.RoundedBorder()).BorderForeground(cAccent).Padding(0, 1),
		RowCard:       lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(cBorder).Padding(0, 1),
		RowCardActive: lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(cAccent).Padding(0, 1),
		PaletteBox:    lipgloss.NewStyle().Border(lipgloss.NormalBorder()).BorderForeground(lipgloss.Color("#3a4668")).Padding(0, 1),
		LockBanner:    lipgloss.NewStyle().Background(lipgloss.Color("#2a2114")).Foreground(cWarn).Border(lipgloss.RoundedBorder()).BorderForeground(cWarn).Padding(0, 1),
		ToastOK:       lipgloss.NewStyle().Foreground(cOK).Bold(true),
		ToastErr:      lipgloss.NewStyle().Foreground(cCrit).Bold(true),
		Footer:        lipgloss.NewStyle().Background(cSurf).Foreground(cMuted).Padding(0, 1),
		ModalBox:      lipgloss.NewStyle().Border(lipgloss.DoubleBorder()).BorderForeground(cWarn).Padding(1, 2),
		ModalTitle:    lipgloss.NewStyle().Bold(true).Foreground(cWarn),
		Muted:         lipgloss.NewStyle().Foreground(cMuted),
		Warn:          lipgloss.NewStyle().Foreground(cWarn).Bold(true),
		Critical:      lipgloss.NewStyle().Foreground(cCrit).Bold(true),
		OK:            lipgloss.NewStyle().Foreground(cOK).Bold(true),
		Accent:        lipgloss.NewStyle().Foreground(cCyan).Bold(true),
	}
}

func resolveSwatchColor(raw string) color.Color {
	c := strings.TrimSpace(strings.ToLower(raw))
	switch c {
	case "black":
		return lipgloss.Color("0")
	case "red":
		return lipgloss.Color("1")
	case "green":
		return lipgloss.Color("2")
	case "yellow":
		return lipgloss.Color("3")
	case "blue":
		return lipgloss.Color("4")
	case "magenta":
		return lipgloss.Color("5")
	case "cyan":
		return lipgloss.Color("6")
	case "white":
		return lipgloss.Color("7")
	case "gray", "grey", "bright_black":
		return lipgloss.Color("8")
	case "bright_red":
		return lipgloss.Color("9")
	case "bright_green":
		return lipgloss.Color("10")
	case "bright_yellow":
		return lipgloss.Color("11")
	case "bright_blue":
		return lipgloss.Color("12")
	case "bright_magenta":
		return lipgloss.Color("13")
	case "bright_cyan":
		return lipgloss.Color("14")
	case "bright_white":
		return lipgloss.Color("15")
	case "", "default":
		return lipgloss.Color("7")
	default:
		return lipgloss.Color(c)
	}
}

func tText(tr port.Translator, locale, key, fallback string) string {
	if tr == nil {
		return fallback
	}
	v := tr.Text(locale, key, nil)
	if v == "" || v == key {
		return fallback
	}
	return v
}

func moduleDisplayName(tr port.Translator, locale, modID string) string {
	if strings.HasPrefix(modID, "custom:") {
		return modID
	}
	return tText(tr, locale, "module."+modID, modID)
}

func colorSlotDisplayName(tr port.Translator, locale, slot string) string {
	return tText(tr, locale, "color."+slot, slot)
}

func padRightVisible(s string, width int) string {
	w := uniseg.StringWidth(s)
	if w >= width {
		return s
	}
	return s + strings.Repeat(" ", width-w)
}

func truncateVisible(s string, maxW int) string {
	if maxW <= 0 {
		return ""
	}
	if uniseg.StringWidth(s) <= maxW {
		return s
	}
	var b strings.Builder
	cur := 0
	gr := uniseg.NewGraphemes(s)
	for gr.Next() {
		g := gr.Str()
		gw := uniseg.StringWidth(g)
		if cur+gw > maxW-1 {
			break
		}
		b.WriteString(g)
		cur += gw
	}
	b.WriteString("…")
	return b.String()
}

// clipLineVisible hard-clips a single line (potentially containing ANSI CSI or OSC-8 sequences)
// so its rendered visible width is strictly <= maxW. Open OSC-8 hyperlinks and SGR styles are
// closed cleanly when truncation occurs so styling never bleeds into surrounding borders.
func clipLineVisible(line string, maxW int) string {
	if maxW <= 0 || line == "" {
		return ""
	}
	if uniseg.StringWidth(stripANSISeq(line)) <= maxW {
		return line
	}

	var b strings.Builder
	b.Grow(len(line))
	curW := 0
	sawCSI := false
	osc8Open := false
	clipped := false

	i := 0
	for i < len(line) {
		if line[i] == 0x1b && i+1 < len(line) {
			next := line[i+1]
			if next == '[' {
				// CSI sequence: ESC [ [0-9;?]* [ -/]* [@-~]
				j := i + 2
				for j < len(line) && (line[j] < 0x40 || line[j] > 0x7e) {
					j++
				}
				if j < len(line) {
					j++
				}
				seq := line[i:j]
				b.WriteString(seq)
				sawCSI = true
				i = j
				continue
			}
			if next == ']' {
				// OSC sequence: terminated by BEL (0x07) or ST (ESC \)
				j := i + 2
				for j < len(line) {
					if line[j] == 0x07 {
						j++
						break
					}
					if line[j] == 0x1b && j+1 < len(line) && line[j+1] == '\\' {
						j += 2
						break
					}
					j++
				}
				seq := line[i:j]
				if strings.HasPrefix(seq, "\x1b]8;") {
					// Open hyperlink if URI after second ';' is non-empty.
					parts := strings.SplitN(seq, ";", 3)
					if len(parts) == 3 {
						uri := strings.TrimSuffix(strings.TrimSuffix(parts[2], "\x1b\\"), "\x07")
						osc8Open = uri != ""
					}
				}
				b.WriteString(seq)
				i = j
				continue
			}
		}

		// Plain text segment until next ESC.
		j := i + 1
		for j < len(line) && line[j] != 0x1b {
			j++
		}
		seg := line[i:j]
		gr := uniseg.NewGraphemes(seg)
		for gr.Next() {
			g := gr.Str()
			gw := uniseg.StringWidth(g)
			if curW+gw > maxW {
				clipped = true
				break
			}
			b.WriteString(g)
			curW += gw
		}
		if clipped {
			break
		}
		i = j
	}

	if clipped {
		if osc8Open {
			b.WriteString("\x1b]8;;\x1b\\")
		}
		if sawCSI {
			b.WriteString("\x1b[0m")
		}
	}
	return b.String()
}

// hardWrapPlain hard-wraps plain text (such as compact single-line UiTree JSON) by grapheme
// cluster so every returned line has visible width strictly <= maxW.
func hardWrapPlain(s string, maxW int) []string {
	if maxW <= 0 {
		return nil
	}
	rawLines := strings.Split(s, "\n")
	out := make([]string, 0, len(rawLines))
	for _, rl := range rawLines {
		if rl == "" {
			out = append(out, "")
			continue
		}
		var cur strings.Builder
		curW := 0
		gr := uniseg.NewGraphemes(rl)
		for gr.Next() {
			g := gr.Str()
			gw := uniseg.StringWidth(g)
			if gw > maxW {
				// Replace over-wide grapheme (e.g. wide CJK when maxW == 1) with width-1 placeholder.
				g = "."
				gw = 1
			}
			if curW > 0 && curW+gw > maxW {
				out = append(out, cur.String())
				cur.Reset()
				curW = 0
			}
			cur.WriteString(g)
			curW += gw
		}
		out = append(out, cur.String())
	}
	return out
}

// renderSingleLineBar renders a single-line styled chrome bar (header or footer) bounded strictly
// to width w without wrapping onto a second line even on tiny terminals.
func renderSingleLineBar(style lipgloss.Style, content string, w int) string {
	if w <= 0 {
		return ""
	}
	s := style
	if w <= s.GetHorizontalFrameSize() {
		s = s.Padding(0, 0)
	}
	innerW := w - s.GetHorizontalFrameSize()
	if innerW < 1 {
		innerW = 1
	}
	clipped := clipLineVisible(content, innerW)
	rendered := s.Width(w).MaxWidth(w).Render(clipped)
	if idx := strings.IndexByte(rendered, '\n'); idx >= 0 {
		rendered = rendered[:idx]
	}
	return clipLineVisible(rendered, w)
}

// finalizeViewport assembles non-empty top blocks, body, optional bottom chrome, and a pinned
// single-line footer into an exact (w x h) AltScreen frame:
//   - empty/hidden blocks are omitted without inserting ghost blank lines;
//   - total physical line count is strictly == h;
//   - footer is pinned at line index h-1;
//   - every physical line has visible width strictly <= w.
func finalizeViewport(topBlocks []string, body string, bottomBlocks []string, footerLine string, w, h int) string {
	if h <= 0 || w <= 0 {
		return ""
	}
	footer := clipLineVisible(footerLine, w)
	if idx := strings.IndexByte(footer, '\n'); idx >= 0 {
		footer = clipLineVisible(footer[:idx], w)
	}
	if h == 1 {
		return footer
	}

	availAbove := h - 1
	var aboveBottom []string
	for _, blk := range bottomBlocks {
		if blk == "" {
			continue
		}
		for _, ln := range strings.Split(blk, "\n") {
			aboveBottom = append(aboveBottom, clipLineVisible(ln, w))
		}
	}
	if len(aboveBottom) > availAbove {
		aboveBottom = aboveBottom[len(aboveBottom)-availAbove:]
	}

	availMain := availAbove - len(aboveBottom)
	var mainLines []string
	for _, blk := range topBlocks {
		if blk == "" {
			continue
		}
		for _, ln := range strings.Split(blk, "\n") {
			mainLines = append(mainLines, clipLineVisible(ln, w))
		}
	}
	if body != "" {
		for _, ln := range strings.Split(body, "\n") {
			mainLines = append(mainLines, clipLineVisible(ln, w))
		}
	}

	if len(mainLines) > availMain {
		mainLines = mainLines[:availMain]
	}
	for len(mainLines) < availMain {
		mainLines = append(mainLines, "")
	}

	all := make([]string, 0, h)
	all = append(all, mainLines...)
	all = append(all, aboveBottom...)
	all = append(all, footer)
	return strings.Join(all, "\n")
}
