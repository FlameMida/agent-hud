package tui

import (
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"

	"github.com/rivo/uniseg"

	"github.com/FlameMida/agent-hud/internal/domain/config"
)

// renderFormRow enforces deterministic 2-column grid alignment on standard terminals (width >= 90)
// and uniform 2-row stacked layout on narrow terminals (width < 90), with dual-line labels
// (localized name above + exact JSONC property path underneath).
func (m *StudioModel) renderFormRow(label, propPath string, optionChips []string, editorW int, focused bool) string {
	marker := "  "
	lblStyle := m.styles.FieldLabel
	if focused {
		marker = "▸ "
		lblStyle = m.styles.FieldLabelFoc
	}

	// Narrow terminal (<90 cols or narrow editor pane): uniformly stack ALL fields vertically.
	if (m.width > 0 && m.width < 90) || editorW < 56 {
		if editorW < 1 {
			editorW = 1
		}
		optW := editorW - 2
		if optW < 1 {
			optW = 1
		}
		wrapped := wrapChipLines(optionChips, optW)
		var out []string
		out = append(out, clipLineVisible(marker+lblStyle.Render(label), editorW))
		out = append(out, clipLineVisible("  "+m.styles.FieldProp.Render(propPath), editorW))
		for _, line := range wrapped {
			out = append(out, clipLineVisible("  "+line, editorW))
		}
		return strings.Join(out, "\n") + "\n"
	}

	// Standard terminal (>=90 cols): locked 2-column grid (fixed left label col + right option col with in-column wrapping).
	leftColW := 34
	if editorW >= 96 {
		leftColW = 38
	} else if editorW < 76 {
		leftColW = 28
	}
	rightColW := editorW - leftColW - 2
	if rightColW < 1 {
		rightColW = 1
	}

	leftLine1 := padRightVisible(truncateVisible(marker+label, leftColW), leftColW)
	leftLine2 := padRightVisible(truncateVisible("  "+propPath, leftColW), leftColW)
	leftBlank := strings.Repeat(" ", leftColW)

	leftStyled1 := lblStyle.Render(leftLine1)
	leftStyled2 := m.styles.FieldProp.Render(leftLine2)

	optLines := wrapChipLines(optionChips, rightColW)
	if len(optLines) == 0 {
		optLines = []string{""}
	}

	rowCount := len(optLines)
	if rowCount < 2 {
		rowCount = 2
	}

	var rows []string
	for i := 0; i < rowCount; i++ {
		var lCol string
		switch i {
		case 0:
			lCol = leftStyled1
		case 1:
			lCol = leftStyled2
		default:
			lCol = leftBlank
		}
		rCol := ""
		if i < len(optLines) {
			rCol = optLines[i]
		}
		rows = append(rows, lCol+"  "+rCol)
	}
	return strings.Join(rows, "\n") + "\n"
}

func (m *StudioModel) chipStyled(text string, active bool) string {
	if active {
		return m.styles.ChipActive.Render(text)
	}
	return m.styles.Chip.Render(text)
}

func wrapChips(chips []string, maxW int) string {
	return strings.Join(wrapChipLines(chips, maxW), "\n")
}

func wrapChipLines(chips []string, maxW int) []string {
	if maxW < 1 {
		maxW = 1
	}
	var lines []string
	var cur strings.Builder
	curW := 0
	for _, ch := range chips {
		w := uniseg.StringWidth(stripANSISeq(ch))
		if w > maxW {
			ch = clipLineVisible(ch, maxW)
			w = uniseg.StringWidth(stripANSISeq(ch))
		}
		if curW > 0 && curW+1+w > maxW {
			lines = append(lines, cur.String())
			cur.Reset()
			curW = 0
		}
		if curW > 0 {
			cur.WriteByte(' ')
			curW++
		}
		cur.WriteString(ch)
		curW += w
	}
	if cur.Len() > 0 {
		lines = append(lines, cur.String())
	}
	return lines
}

// ── Section 1: Preset & Multi-Language ─────────────────────────────────────────

func (m *StudioModel) renderSection1(editorW int) string {
	tr := m.deps.Translator
	loc := m.locale
	eff := m.effectiveEditProfile()

	curPreset := eff.Preset
	if curPreset == "" {
		curPreset = "full"
	}
	var presetChips []string
	for _, p := range PresetOptions {
		lbl := fmt.Sprintf("%s (%s)", tText(tr, loc, "tui.opt.preset."+p, p), p)
		presetChips = append(presetChips, m.chipStyled(lbl, curPreset == p))
	}

	curLocale := eff.Locale
	if curLocale == "" {
		curLocale = "auto"
	}
	localeLabels := map[string]string{
		"auto":  tText(tr, loc, "tui.opt.locale.auto", "Auto") + " (auto)",
		"en":    "English (en)",
		"zh-CN": "简体中文 (zh-CN)",
		"zh-TW": "繁體中文 (zh-TW)",
		"ja":    "日本語 (ja)",
		"ko":    "한국어 (ko)",
	}
	var localeChips []string
	for _, l := range LocaleOptions {
		localeChips = append(localeChips, m.chipStyled(localeLabels[l], curLocale == l))
	}

	curHUDLocale := eff.HUDLocale
	if curHUDLocale == "" {
		curHUDLocale = "inherit"
	}
	hudLabels := map[string]string{
		"inherit": tText(tr, loc, "tui.opt.locale.inherit", "Inherit") + " (inherit)",
		"en":      "English (en)",
		"zh-CN":   "简体中文 (zh-CN)",
		"zh-TW":   "繁體中文 (zh-TW)",
		"ja":      "日本語 (ja)",
		"ko":      "한국어 (ko)",
	}
	var hudChips []string
	for _, hl := range HUDLocaleOptions {
		hudChips = append(hudChips, m.chipStyled(hudLabels[hl], curHUDLocale == hl))
	}

	return strings.Join([]string{
		m.renderFormRow(tText(tr, loc, "tui.field.preset", "Layout Preset"), m.propPath("preset"), presetChips, editorW, m.fieldIdx == 0),
		m.renderFormRow(tText(tr, loc, "tui.field.locale", "UI Language"), m.propPath("locale"), localeChips, editorW, m.fieldIdx == 1),
		m.renderFormRow(tText(tr, loc, "tui.field.hud_locale", "HUD Short-Label Language"), m.propPath("hudLocale"), hudChips, editorW, m.fieldIdx == 2),
		m.renderFormRow(tText(tr, loc, "tui.field.setup_wizard", "Guided Setup Wizard"), "agent-hud setup",
			[]string{m.chipStyled(tText(tr, loc, "tui.opt.run_wizard", "Open Setup Wizard →"), m.fieldIdx == 3)},
			editorW, m.fieldIdx == 3),
	}, "")
}

func (m *StudioModel) handleSection1Key(key string) bool {
	switch key {
	case "up", "k":
		if m.fieldIdx > 0 {
			m.fieldIdx--
		}
		return true
	case "down", "j":
		if m.fieldIdx < 3 {
			m.fieldIdx++
		}
		return true
	case "left", "right", "enter", " ", "space":
		delta := 1
		if key == "left" {
			delta = -1
		}
		eff := m.effectiveEditProfile()
		switch m.fieldIdx {
		case 0: // preset
			cur := eff.Preset
			if cur == "" {
				cur = "full"
			}
			next := cycleOption(PresetOptions, cur, delta)
			m.mutateEditTarget(func(p *config.Profile) {
				p.Preset = next
				p.Layout.Rows = nil
				p.Layout.Narrow.Rows = nil
				p.Layout.Narrow.HideSegments = nil
				p.ExplicitWideRows = false
				p.ExplicitNarrowRows = false
				p.ExplicitHideSegments = false
			})
			return true
		case 1: // locale
			cur := eff.Locale
			if cur == "" {
				cur = "auto"
			}
			next := cycleOption(LocaleOptions, cur, delta)
			m.mutateEditTarget(func(p *config.Profile) { p.Locale = next })
			if m.activeEditHost() == "" {
				m.refreshLocale()
			}
			return true
		case 2: // hudLocale
			cur := eff.HUDLocale
			if cur == "" {
				cur = "inherit"
			}
			next := cycleOption(HUDLocaleOptions, cur, delta)
			m.mutateEditTarget(func(p *config.Profile) { p.HUDLocale = next })
			return true
		case 3: // open setup wizard (guard dirty changes first)
			if key == "enter" || key == " " || key == "space" {
				if m.dirty {
					m.pendingWizard = true
					m.activeModal = "quit"
				} else {
					m.openWizard = true
				}
				return true
			}
		}
	}
	return false
}

// ── Section 3: Metrics & Progress Bars ─────────────────────────────────────────

func (m *StudioModel) activeMetricScope() string {
	if m.metricScopeIdx < 0 || m.metricScopeIdx >= len(MetricScopes) {
		return "default"
	}
	return MetricScopes[m.metricScopeIdx]
}

func (m *StudioModel) currentMetricSpec() config.MetricDisplaySpec {
	scope := m.activeMetricScope()
	target := m.readEditTarget()
	if scope == "default" {
		return target.Metrics.Default
	}
	if target.Metrics.Modules != nil {
		return target.Metrics.Modules[scope]
	}
	return config.MetricDisplaySpec{}
}

func (m *StudioModel) mutateCurrentMetricSpec(fn func(spec *config.MetricDisplaySpec)) {
	scope := m.activeMetricScope()
	m.mutateEditTarget(func(p *config.Profile) {
		if scope == "default" {
			fn(&p.Metrics.Default)
		} else {
			if p.Metrics.Modules == nil {
				p.Metrics.Modules = make(map[string]config.MetricDisplaySpec)
			}
			spec := p.Metrics.Modules[scope]
			fn(&spec)
			if spec == (config.MetricDisplaySpec{}) {
				delete(p.Metrics.Modules, scope)
				if len(p.Metrics.Modules) == 0 {
					p.Metrics.Modules = nil
				}
			} else {
				p.Metrics.Modules[scope] = spec
			}
		}
	})
}

func (m *StudioModel) metricPropPrefix() string {
	scope := m.activeMetricScope()
	if scope == "default" {
		return m.propPath("metrics.default")
	}
	return m.propPath("metrics.modules." + scope)
}

func (m *StudioModel) renderSection3(editorW int) string {
	tr := m.deps.Translator
	loc := m.locale
	scope := m.activeMetricScope()
	spec := m.currentMetricSpec()
	effSpec := m.effectiveEditProfile().MetricSpecFor(scope)
	target := m.readEditTarget()
	prefix := m.metricPropPrefix()

	var scopeChips []string
	for _, sc := range MetricScopes {
		lbl := tText(tr, loc, "tui.opt.metric_default", "Global Default") + " (default)"
		if sc != "default" {
			lbl = fmt.Sprintf("%s (%s)", moduleDisplayName(tr, loc, sc), sc)
			if modSpec, ok := target.Metrics.Modules[sc]; ok && modSpec != (config.MetricDisplaySpec{}) {
				lbl = "● " + lbl
			}
		}
		scopeChips = append(scopeChips, m.chipStyled(lbl, sc == scope))
	}

	valOpts := ValueFormatOptions
	if scope != "default" || m.activeEditHost() != "" {
		valOpts = append([]string{""}, ValueFormatOptions...)
	}
	var valChips []string
	for _, opt := range valOpts {
		lbl := tText(tr, loc, "tui.opt.inherit", "Inherit") + " (inherit)"
		if opt != "" {
			lbl = fmt.Sprintf("%s (%s)", tText(tr, loc, "tui.opt.val."+opt, opt), opt)
		}
		active := spec.ValueFormat == opt || (scope == "default" && m.activeEditHost() == "" && spec.ValueFormat == "" && opt == "both")
		valChips = append(valChips, m.chipStyled(lbl, active))
	}

	barOpts := BarStyleOptions
	if scope != "default" || m.activeEditHost() != "" {
		barOpts = append([]string{""}, BarStyleOptions...)
	}
	var barChips []string
	for _, opt := range barOpts {
		lbl := tText(tr, loc, "tui.opt.inherit", "Inherit") + " (inherit)"
		if opt != "" {
			lbl = fmt.Sprintf("%s (%s)", tText(tr, loc, "tui.opt.bar."+opt, opt), opt)
		}
		active := spec.BarStyle == opt || (scope == "default" && m.activeEditHost() == "" && spec.BarStyle == "" && opt == "bar")
		barChips = append(barChips, m.chipStyled(lbl, active))
	}

	bw := spec.BarWidth
	bwLbl := fmt.Sprintf("%d", bw)
	if bw == 0 {
		bwLbl = fmt.Sprintf("%s (%d)", tText(tr, loc, "tui.opt.inherit", "Inherit"), effSpec.BarWidth)
	}
	nbw := spec.NarrowBarWidth
	nbwLbl := fmt.Sprintf("%d", nbw)
	if nbw == 0 {
		nbwLbl = fmt.Sprintf("%s (%d)", tText(tr, loc, "tui.opt.inherit", "Inherit"), effSpec.NarrowBarWidth)
	}

	filledLbl := spec.BarFilled
	if filledLbl == "" {
		filledLbl = tText(tr, loc, "tui.opt.inherit", "Default") + " (█ / ▰ / ■)"
	}
	emptyLbl := spec.BarEmpty
	if emptyLbl == "" {
		emptyLbl = tText(tr, loc, "tui.opt.inherit", "Default") + " (░ / ▱ / ■)"
	}

	rows := []string{
		m.renderFormRow(tText(tr, loc, "tui.field.metric_scope", "Metric Target Scope"), prefix, scopeChips, editorW, m.fieldIdx == 0),
		m.renderFormRow(tText(tr, loc, "tui.field.value_format", "Value Format"), prefix+".valueFormat", valChips, editorW, m.fieldIdx == 1),
		m.renderFormRow(tText(tr, loc, "tui.field.bar_style", "Bar Style"), prefix+".barStyle", barChips, editorW, m.fieldIdx == 2),
		m.renderFormRow(tText(tr, loc, "tui.field.bar_width", "Wide Bar Width"), prefix+".barWidth", []string{m.chipStyled(bwLbl, m.fieldIdx == 3)}, editorW, m.fieldIdx == 3),
		m.renderFormRow(tText(tr, loc, "tui.field.narrow_bar_width", "Narrow Bar Width"), prefix+".narrowBarWidth", []string{m.chipStyled(nbwLbl, m.fieldIdx == 4)}, editorW, m.fieldIdx == 4),
		m.renderFormRow(tText(tr, loc, "tui.field.bar_filled", "Filled Bar Glyph"), prefix+".barFilled", []string{m.chipStyled(filledLbl+" [Enter]", m.fieldIdx == 5)}, editorW, m.fieldIdx == 5),
		m.renderFormRow(tText(tr, loc, "tui.field.bar_empty", "Empty Bar Glyph"), prefix+".barEmpty", []string{m.chipStyled(emptyLbl+" [Enter]", m.fieldIdx == 6)}, editorW, m.fieldIdx == 6),
	}
	if scope != "default" {
		rows = append(rows, m.renderFormRow(
			tText(tr, loc, "tui.field.metric_reset", "Reset Module Override"),
			prefix,
			[]string{m.chipStyled("↺ "+tText(tr, loc, "tui.field.metric_reset", "Reset to Inherit"), m.fieldIdx == 7)},
			editorW,
			m.fieldIdx == 7,
		))
	}
	return strings.Join(rows, "")
}

func (m *StudioModel) handleSection3Key(key string) bool {
	maxField := 6
	if m.activeMetricScope() != "default" {
		maxField = 7
	}
	switch key {
	case "up", "k":
		if m.fieldIdx > 0 {
			m.fieldIdx--
		}
		return true
	case "down", "j":
		if m.fieldIdx < maxField {
			m.fieldIdx++
		}
		return true
	case "left", "right", "enter", " ", "space":
		delta := 1
		if key == "left" {
			delta = -1
		}
		scope := m.activeMetricScope()
		switch m.fieldIdx {
		case 0: // scope
			m.metricScopeIdx = (m.metricScopeIdx + delta + len(MetricScopes)) % len(MetricScopes)
			if m.metricScopeIdx == 0 && m.fieldIdx > 6 {
				m.fieldIdx = 6
			}
			return true
		case 1: // valueFormat
			opts := ValueFormatOptions
			if scope != "default" || m.activeEditHost() != "" {
				opts = append([]string{""}, ValueFormatOptions...)
			}
			m.mutateCurrentMetricSpec(func(s *config.MetricDisplaySpec) {
				cur := s.ValueFormat
				if scope == "default" && m.activeEditHost() == "" && cur == "" {
					cur = "both"
				}
				s.ValueFormat = cycleOption(opts, cur, delta)
			})
			return true
		case 2: // barStyle
			opts := BarStyleOptions
			if scope != "default" || m.activeEditHost() != "" {
				opts = append([]string{""}, BarStyleOptions...)
			}
			m.mutateCurrentMetricSpec(func(s *config.MetricDisplaySpec) {
				cur := s.BarStyle
				if scope == "default" && m.activeEditHost() == "" && cur == "" {
					cur = "bar"
				}
				s.BarStyle = cycleOption(opts, cur, delta)
			})
			return true
		case 3: // barWidth 1..40
			effW := m.effectiveEditProfile().MetricSpecFor(scope).BarWidth
			m.mutateCurrentMetricSpec(func(s *config.MetricDisplaySpec) {
				w := s.BarWidth
				if w == 0 {
					w = effW
				}
				w += delta
				if w < 1 {
					w = 1
				}
				if w > 40 {
					w = 40
				}
				s.BarWidth = w
			})
			return true
		case 4: // narrowBarWidth 1..20
			effNW := m.effectiveEditProfile().MetricSpecFor(scope).NarrowBarWidth
			m.mutateCurrentMetricSpec(func(s *config.MetricDisplaySpec) {
				w := s.NarrowBarWidth
				if w == 0 {
					w = effNW
				}
				w += delta
				if w < 1 {
					w = 1
				}
				if w > 20 {
					w = 20
				}
				s.NarrowBarWidth = w
			})
			return true
		case 5: // barFilled
			if key == "enter" {
				m.startTextEdit("barFilled", m.metricPropPrefix()+".barFilled", m.currentMetricSpec().BarFilled)
				return true
			}
			glyphs := []string{"", "█", "▆", "▅", "▰", "━", "■", "#", "="}
			m.mutateCurrentMetricSpec(func(s *config.MetricDisplaySpec) {
				s.BarFilled = cycleOption(glyphs, s.BarFilled, delta)
			})
			return true
		case 6: // barEmpty
			if key == "enter" {
				m.startTextEdit("barEmpty", m.metricPropPrefix()+".barEmpty", m.currentMetricSpec().BarEmpty)
				return true
			}
			glyphs := []string{"", "░", "█", "▆", "▅", "▱", "─", "■", "·", "-"}
			m.mutateCurrentMetricSpec(func(s *config.MetricDisplaySpec) {
				s.BarEmpty = cycleOption(glyphs, s.BarEmpty, delta)
			})
			return true
		case 7: // reset module override
			if scope != "default" && (key == "enter" || key == " " || key == "space") {
				m.mutateEditTarget(func(p *config.Profile) {
					delete(p.Metrics.Modules, scope)
					if len(p.Metrics.Modules) == 0 {
						p.Metrics.Modules = nil
					}
				})
				return true
			}
		}
	}
	return false
}

// ── Section 4: Theme & 10 Semantic Colors ──────────────────────────────────────

func (m *StudioModel) getColorSlot(slot string) string {
	c := m.readEditTarget().Theme.Colors
	switch slot {
	case "ok":
		return c.OK
	case "warn":
		return c.Warn
	case "critical":
		return c.Critical
	case "model":
		return c.Model
	case "project":
		return c.Project
	case "git":
		return c.Git
	case "muted":
		return c.Muted
	case "accent":
		return c.Accent
	case "separator":
		return c.Separator
	case "number":
		return c.Number
	}
	return ""
}

func (m *StudioModel) setColorSlot(slot, val string) {
	m.mutateEditTarget(func(p *config.Profile) {
		c := &p.Theme.Colors
		switch slot {
		case "ok":
			c.OK = val
		case "warn":
			c.Warn = val
		case "critical":
			c.Critical = val
		case "model":
			c.Model = val
		case "project":
			c.Project = val
		case "git":
			c.Git = val
		case "muted":
			c.Muted = val
		case "accent":
			c.Accent = val
		case "separator":
			c.Separator = val
		case "number":
			c.Number = val
		}
	})
}

func (m *StudioModel) renderSection4(editorW int) string {
	tr := m.deps.Translator
	loc := m.locale
	rawTarget := m.readEditTarget()
	effTheme := m.effectiveEditProfile().EffectiveTheme()
	resetHint := tText(tr, loc, "tui.opt.reset_inherit", "[Backspace/u] Inherit")

	rawThemeName := rawTarget.Theme.Name
	inheritLbl := tText(tr, loc, "tui.opt.inherit", "Inherit Global")
	if rawThemeName == "" && effTheme.Name != "" {
		inheritLbl = fmt.Sprintf("%s (→ %s)", inheritLbl, effTheme.Name)
	}
	themeChips := []string{m.chipStyled(inheritLbl, rawThemeName == "")}
	for _, name := range config.ThemeNames() {
		lbl := fmt.Sprintf("%s (%s)", tText(tr, loc, "tui.opt.theme."+name, name), name)
		themeChips = append(themeChips, m.chipStyled(lbl, rawThemeName == name))
	}
	themeChips = append(themeChips, m.chipStyled(resetHint, false))

	var iconChips []string
	for _, ic := range IconOptions {
		lbl := fmt.Sprintf("%s (%s)", tText(tr, loc, "tui.opt.icons."+ic, ic), ic)
		iconChips = append(iconChips, m.chipStyled(lbl, effTheme.Icons == ic))
	}

	var sepChips []string
	for _, sep := range SeparatorPresets {
		sepChips = append(sepChips, m.chipStyled(fmt.Sprintf("%q", sep), effTheme.Separator == sep))
	}
	sepChips = append(sepChips, m.chipStyled(tText(tr, loc, "tui.opt.custom", "[Enter] Custom"), false))

	var rows []string
	rows = append(rows, m.renderFormRow(tText(tr, loc, "tui.field.theme_name", "Color Theme"), m.propPath("theme.name"), themeChips, editorW, m.fieldIdx == 0))
	rows = append(rows, m.renderFormRow(tText(tr, loc, "tui.field.icons", "Icon Style"), m.propPath("theme.icons"), iconChips, editorW, m.fieldIdx == 1))
	rows = append(rows, m.renderFormRow(tText(tr, loc, "tui.field.separator", "Separator"), m.propPath("theme.separator"), sepChips, editorW, m.fieldIdx == 2))

	effColors := effTheme.Colors
	effValFor := func(slot string) string {
		switch slot {
		case "ok":
			return effColors.OK
		case "warn":
			return effColors.Warn
		case "critical":
			return effColors.Critical
		case "model":
			return effColors.Model
		case "project":
			return effColors.Project
		case "git":
			return effColors.Git
		case "muted":
			return effColors.Muted
		case "accent":
			return effColors.Accent
		case "separator":
			return effColors.Separator
		case "number":
			return effColors.Number
		}
		return "default"
	}

	for i, slot := range ColorSlots {
		val := m.getColorSlot(slot)
		eff := val
		if eff == "" {
			eff = effValFor(slot)
		}
		swatch := "■"
		if !m.styles.NoColor {
			swatch = m.styles.FieldLabel.Foreground(resolveSwatchColor(eff)).Render("■")
		}
		display := fmt.Sprintf("%s %s [←/→ · Enter]", swatch, eff)
		if val == "" {
			display = fmt.Sprintf("%s %s (%s)", swatch, eff, tText(tr, loc, "tui.opt.inherit", "Inherit Global"))
		}
		rows = append(rows, m.renderFormRow(
			colorSlotDisplayName(tr, loc, slot),
			m.propPath("theme.colors."+slot),
			[]string{m.chipStyled(display, m.fieldIdx == i+3)},
			editorW,
			m.fieldIdx == i+3,
		))
	}
	return strings.Join(rows, "")
}

func (m *StudioModel) handleSection4Key(key string) bool {
	maxField := len(ColorSlots) + 2
	switch key {
	case "up", "k":
		if m.fieldIdx > 0 {
			m.fieldIdx--
		}
		return true
	case "down", "j":
		if m.fieldIdx < maxField {
			m.fieldIdx++
		}
		return true
	case "backspace", "u":
		// Scoped single-field reset to inherit: removes ONLY the focused field from the current
		// editing layer (base or hostOverrides.<host>) without disturbing sibling fields or colors.
		switch m.fieldIdx {
		case 0:
			m.mutateEditTarget(func(p *config.Profile) { p.Theme.Name = "" })
			return true
		case 1:
			m.mutateEditTarget(func(p *config.Profile) { p.Theme.Icons = "" })
			return true
		case 2:
			m.mutateEditTarget(func(p *config.Profile) { p.Theme.Separator = "" })
			return true
		default:
			slotIdx := m.fieldIdx - 3
			if slotIdx >= 0 && slotIdx < len(ColorSlots) {
				m.setColorSlot(ColorSlots[slotIdx], "")
				return true
			}
		}
		return false
	case "left", "right", "enter", " ", "space":
		delta := 1
		if key == "left" {
			delta = -1
		}
		if m.fieldIdx == 0 {
			opts := append([]string{""}, config.ThemeNames()...)
			cur := m.readEditTarget().Theme.Name
			next := cycleOption(opts, cur, delta)
			m.mutateEditTarget(func(p *config.Profile) { p.Theme.Name = next })
			return true
		}
		if m.fieldIdx == 1 {
			cur := m.effectiveEditProfile().EffectiveTheme().Icons
			next := cycleOption(IconOptions, cur, delta)
			m.mutateEditTarget(func(p *config.Profile) { p.Theme.Icons = next })
			return true
		}
		if m.fieldIdx == 2 {
			if key == "enter" {
				m.startTextEdit("separator", m.propPath("theme.separator"), m.effectiveEditProfile().EffectiveTheme().Separator)
				return true
			}
			cur := m.effectiveEditProfile().EffectiveTheme().Separator
			next := cycleOption(SeparatorPresets, cur, delta)
			m.mutateEditTarget(func(p *config.Profile) { p.Theme.Separator = next })
			return true
		}
		slotIdx := m.fieldIdx - 3
		if slotIdx >= 0 && slotIdx < len(ColorSlots) {
			slot := ColorSlots[slotIdx]
			if key == "enter" {
				m.startTextEdit("color:"+slot, m.propPath("theme.colors."+slot), m.getColorSlot(slot))
				return true
			}
			cur := m.getColorSlot(slot)
			m.setColorSlot(slot, cycleOption(ColorPresets, cur, delta))
			return true
		}
	}
	return false
}

// ── Section 5: Thresholds & Offline Cost Ledger ────────────────────────────────

func (m *StudioModel) renderSection5(editorW int) string {
	tr := m.deps.Translator
	loc := m.locale
	eff := m.effectiveEditProfile()
	rawTarget := m.readEditTarget()
	effTh := eff.EffectiveThresholds()

	curCurrency := eff.Cost.Currency
	if curCurrency == "" {
		curCurrency = "$"
	}
	currLabels := map[string]string{
		"$":    tText(tr, loc, "tui.opt.currency.usd", "USD ($)"),
		"¥":    tText(tr, loc, "tui.opt.currency.cny", "CNY (¥)"),
		"both": tText(tr, loc, "tui.opt.currency.both", "Dual ($/¥)"),
	}
	var currChips []string
	for _, c := range CurrencyOptions {
		currChips = append(currChips, m.chipStyled(currLabels[c], curCurrency == c))
	}

	fx := eff.Cost.FXRateCNY
	if fx <= 0 {
		fx = 7.2
	}
	onLbl := tText(tr, loc, "tui.opt.bool.on", "Enabled") + " (true)"
	offLbl := tText(tr, loc, "tui.opt.bool.off", "Disabled") + " (false)"
	inheritLbl := tText(tr, loc, "tui.opt.inherit", "Inherit Global")
	effCostStr := "false"
	if eff.CostEnabled() {
		effCostStr = "true"
	}
	costEnabledChips := []string{
		m.chipStyled(fmt.Sprintf("%s (→ %s)", inheritLbl, effCostStr), rawTarget.Cost.Enabled == nil),
		m.chipStyled(onLbl, rawTarget.Cost.Enabled != nil && *rawTarget.Cost.Enabled),
		m.chipStyled(offLbl, rawTarget.Cost.Enabled != nil && !*rawTarget.Cost.Enabled),
	}
	if m.fieldIdx == 6 {
		costEnabledChips = append(costEnabledChips, m.chipStyled(tText(tr, loc, "tui.opt.reset_inherit", "[Backspace/u] Inherit"), false))
	}

	return strings.Join([]string{
		m.renderFormRow(tText(tr, loc, "tui.field.thresh_context_warn", "Context Warn %"), m.propPath("thresholds.context.warn"),
			[]string{m.chipStyled(fmt.Sprintf("%.0f%% [←/→]", effTh.Context.Warn), m.fieldIdx == 0)}, editorW, m.fieldIdx == 0),
		m.renderFormRow(tText(tr, loc, "tui.field.thresh_context_crit", "Context Critical %"), m.propPath("thresholds.context.critical"),
			[]string{m.chipStyled(fmt.Sprintf("%.0f%% [←/→]", effTh.Context.Critical), m.fieldIdx == 1)}, editorW, m.fieldIdx == 1),
		m.renderFormRow(tText(tr, loc, "tui.field.thresh_quota_warn", "Quota Warn %"), m.propPath("thresholds.quota.warn"),
			[]string{m.chipStyled(fmt.Sprintf("%.0f%% [←/→]", effTh.Quota.Warn), m.fieldIdx == 2)}, editorW, m.fieldIdx == 2),
		m.renderFormRow(tText(tr, loc, "tui.field.thresh_quota_crit", "Quota Critical %"), m.propPath("thresholds.quota.critical"),
			[]string{m.chipStyled(fmt.Sprintf("%.0f%% [←/→]", effTh.Quota.Critical), m.fieldIdx == 3)}, editorW, m.fieldIdx == 3),
		m.renderFormRow(tText(tr, loc, "tui.field.thresh_memory_warn", "Memory Warn %"), m.propPath("thresholds.memory.warn"),
			[]string{m.chipStyled(fmt.Sprintf("%.0f%% [←/→]", effTh.Memory.Warn), m.fieldIdx == 4)}, editorW, m.fieldIdx == 4),
		m.renderFormRow(tText(tr, loc, "tui.field.thresh_memory_crit", "Memory Critical %"), m.propPath("thresholds.memory.critical"),
			[]string{m.chipStyled(fmt.Sprintf("%.0f%% [←/→]", effTh.Memory.Critical), m.fieldIdx == 5)}, editorW, m.fieldIdx == 5),
		m.renderFormRow(tText(tr, loc, "tui.field.cost_enabled", "Cost Tracking"), m.propPath("cost.enabled"), costEnabledChips, editorW, m.fieldIdx == 6),
		m.renderFormRow(tText(tr, loc, "tui.field.currency", "Currency"), m.propPath("cost.currency"), currChips, editorW, m.fieldIdx == 7),
		m.renderFormRow(tText(tr, loc, "tui.field.fx_rate", "USD -> CNY Rate"), m.propPath("cost.fxRateCNY"),
			[]string{m.chipStyled(fmt.Sprintf("%.2f [←/→ · Enter]", fx), m.fieldIdx == 8)}, editorW, m.fieldIdx == 8),
		m.renderFormRow(tText(tr, loc, "tui.field.show_daily", "Show Daily Spend"), m.propPath("cost.showDaily"),
			[]string{m.chipStyled(onLbl, eff.ShowDailyEnabled()), m.chipStyled(offLbl, !eff.ShowDailyEnabled())}, editorW, m.fieldIdx == 9),
		m.renderFormRow(tText(tr, loc, "tui.field.show_weekly", "Show Weekly Spend"), m.propPath("cost.showWeekly"),
			[]string{m.chipStyled(onLbl, eff.ShowWeeklyEnabled()), m.chipStyled(offLbl, !eff.ShowWeeklyEnabled())}, editorW, m.fieldIdx == 10),
	}, "")
}

func (m *StudioModel) adjustThreshold(pair *config.ThresholdPair, eff config.ThresholdPair, isCrit bool, delta float64) {
	warn := pair.Warn
	if warn == 0 {
		warn = eff.Warn
	}
	crit := pair.Critical
	if crit == 0 {
		crit = eff.Critical
	}
	if isCrit {
		crit += delta
		if crit < warn {
			crit = warn
		}
		if crit > 100 {
			crit = 100
		}
		pair.Critical = crit
	} else {
		warn += delta
		if warn < 1 {
			warn = 1
		}
		if warn > crit {
			warn = crit
		}
		pair.Warn = warn
	}
}

func (m *StudioModel) handleSection5Key(key string) bool {
	switch key {
	case "up", "k":
		if m.fieldIdx > 0 {
			m.fieldIdx--
		}
		return true
	case "down", "j":
		if m.fieldIdx < 10 {
			m.fieldIdx++
		}
		return true
	case "backspace", "u":
		if m.fieldIdx == 6 {
			m.mutateEditTarget(func(p *config.Profile) { p.Cost.Enabled = nil })
			return true
		}
		return false
	case "left", "right", "enter", " ", "space":
		delta := 1
		if key == "left" {
			delta = -1
		}
		effProf := m.effectiveEditProfile()
		eff := effProf.EffectiveThresholds()
		switch m.fieldIdx {
		case 0:
			m.mutateEditTarget(func(p *config.Profile) {
				m.adjustThreshold(&p.Thresholds.Context, eff.Context, false, float64(delta*5))
			})
			return true
		case 1:
			m.mutateEditTarget(func(p *config.Profile) {
				m.adjustThreshold(&p.Thresholds.Context, eff.Context, true, float64(delta*5))
			})
			return true
		case 2:
			m.mutateEditTarget(func(p *config.Profile) {
				m.adjustThreshold(&p.Thresholds.Quota, eff.Quota, false, float64(delta*5))
			})
			return true
		case 3:
			m.mutateEditTarget(func(p *config.Profile) {
				m.adjustThreshold(&p.Thresholds.Quota, eff.Quota, true, float64(delta*5))
			})
			return true
		case 4:
			m.mutateEditTarget(func(p *config.Profile) {
				m.adjustThreshold(&p.Thresholds.Memory, eff.Memory, false, float64(delta*5))
			})
			return true
		case 5:
			m.mutateEditTarget(func(p *config.Profile) {
				m.adjustThreshold(&p.Thresholds.Memory, eff.Memory, true, float64(delta*5))
			})
			return true
		case 6: // cost.enabled tri-state: inherit (nil) <-> true <-> false
			cur := ""
			if raw := m.readEditTarget().Cost.Enabled; raw != nil {
				if *raw {
					cur = "true"
				} else {
					cur = "false"
				}
			}
			next := cycleOption([]string{"", "true", "false"}, cur, delta)
			m.mutateEditTarget(func(p *config.Profile) {
				switch next {
				case "true":
					v := true
					p.Cost.Enabled = &v
				case "false":
					v := false
					p.Cost.Enabled = &v
				default:
					p.Cost.Enabled = nil
				}
			})
			return true
		case 7:
			cur := effProf.Cost.Currency
			if cur == "" {
				cur = "$"
			}
			next := cycleOption(CurrencyOptions, cur, delta)
			m.mutateEditTarget(func(p *config.Profile) { p.Cost.Currency = next })
			return true
		case 8:
			if key == "enter" {
				fx := effProf.Cost.FXRateCNY
				if fx <= 0 {
					fx = 7.2
				}
				m.startTextEdit("fxRateCNY", m.propPath("cost.fxRateCNY"), fmt.Sprintf("%.2f", fx))
				return true
			}
			fx := effProf.Cost.FXRateCNY
			if fx <= 0 {
				fx = 7.2
			}
			fx += float64(delta) * 0.1
			if fx < 0.1 {
				fx = 0.1
			}
			m.mutateEditTarget(func(p *config.Profile) { p.Cost.FXRateCNY = fx })
			return true
		case 9:
			v := !effProf.ShowDailyEnabled()
			m.mutateEditTarget(func(p *config.Profile) { p.Cost.ShowDaily = &v })
			return true
		case 10:
			v := !effProf.ShowWeeklyEnabled()
			m.mutateEditTarget(func(p *config.Profile) { p.Cost.ShowWeekly = &v })
			return true
		}
	}
	return false
}

// ── Section 6: Per-Host Overrides ──────────────────────────────────────────────

func (m *StudioModel) getHostOverride(host string) *config.Profile {
	if m.draft.HostOverrides == nil {
		return nil
	}
	return m.draft.HostOverrides[host]
}

func (m *StudioModel) ensureHostOverride(host string) *config.Profile {
	if m.draft.HostOverrides == nil {
		m.draft.HostOverrides = make(map[string]*config.Profile)
	}
	if m.draft.HostOverrides[host] == nil {
		m.draft.HostOverrides[host] = &config.Profile{}
	}
	return m.draft.HostOverrides[host]
}

func (m *StudioModel) renderSection6(editorW int) string {
	tr := m.deps.Translator
	loc := m.locale
	editHost := m.activeEditHost()

	layerChips := []string{
		m.chipStyled(tText(tr, loc, "tui.layer.base", "Base Layer")+" (base)", editHost == ""),
	}
	for _, h := range SupportedHosts {
		lbl := h
		if sub := m.getHostOverride(h); sub != nil {
			lbl = "● " + h
		}
		layerChips = append(layerChips, m.chipStyled(lbl, h == editHost))
	}

	targetProp := "hostOverrides"
	if editHost != "" {
		targetProp = "hostOverrides." + editHost
	}

	rows := []string{
		m.renderFormRow(tText(tr, loc, "tui.field.host_target", "Active Host Layer"), targetProp, layerChips, editorW, m.fieldIdx == 0),
		m.styles.Muted.Render("  "+tText(tr, loc, "tui.sec.6.hint", "Selecting a host layer routes Sections 1–5 edits directly into hostOverrides.<host>.")) + "\n\n",
	}

	if editHost == "" {
		return strings.Join(rows, "")
	}

	ov := m.getHostOverride(editHost)
	prefix := "hostOverrides." + editHost
	inheritLbl := tText(tr, loc, "tui.opt.inherit", "Inherit Global")
	curPreset := ""
	curIcons := ""
	curBar := ""
	if ov != nil {
		curPreset = ov.Preset
		curIcons = ov.Theme.Icons
		curBar = ov.Metrics.Default.BarStyle
	}

	var pChips []string
	for _, p := range append([]string{""}, PresetOptions...) {
		lbl := inheritLbl
		if p != "" {
			lbl = fmt.Sprintf("%s (%s)", tText(tr, loc, "tui.opt.preset."+p, p), p)
		}
		pChips = append(pChips, m.chipStyled(lbl, curPreset == p))
	}

	var iChips []string
	for _, ic := range append([]string{""}, IconOptions...) {
		lbl := inheritLbl
		if ic != "" {
			lbl = fmt.Sprintf("%s (%s)", tText(tr, loc, "tui.opt.icons."+ic, ic), ic)
		}
		iChips = append(iChips, m.chipStyled(lbl, curIcons == ic))
	}

	var bChips []string
	for _, bs := range append([]string{""}, BarStyleOptions...) {
		lbl := inheritLbl
		if bs != "" {
			lbl = fmt.Sprintf("%s (%s)", tText(tr, loc, "tui.opt.bar."+bs, bs), bs)
		}
		bChips = append(bChips, m.chipStyled(lbl, curBar == bs))
	}

	rows = append(rows,
		m.renderFormRow(tText(tr, loc, "tui.field.host_override_preset", "Host Preset Override"), prefix+".preset", pChips, editorW, m.fieldIdx == 1),
		m.renderFormRow(tText(tr, loc, "tui.field.host_override_icons", "Host Icon Override"), prefix+".theme.icons", iChips, editorW, m.fieldIdx == 2),
		m.renderFormRow(tText(tr, loc, "tui.field.host_override_bar", "Host Bar Style Override"), prefix+".metrics.default.barStyle", bChips, editorW, m.fieldIdx == 3),
		m.renderFormRow(tText(tr, loc, "tui.field.host_override_clear", "Clear Host Override"), prefix,
			[]string{m.chipStyled("× "+tText(tr, loc, "tui.field.host_override_clear", "Clear Host Override"), m.fieldIdx == 4)},
			editorW, m.fieldIdx == 4),
	)
	return strings.Join(rows, "")
}

func (m *StudioModel) handleSection6Key(key string) bool {
	maxField := 0
	if m.activeEditHost() != "" {
		maxField = 4
	}
	switch key {
	case "up", "k":
		if m.fieldIdx > 0 {
			m.fieldIdx--
		}
		return true
	case "down", "j":
		if m.fieldIdx < maxField {
			m.fieldIdx++
		}
		return true
	case "left", "right", "enter", " ", "space":
		delta := 1
		if key == "left" {
			delta = -1
		}
		layerCount := len(SupportedHosts) + 1 // 0="base", 1..4=SupportedHosts
		if m.fieldIdx == 0 {
			m.hostOverrideIdx = (m.hostOverrideIdx + delta + layerCount) % layerCount
			if h := m.activeEditHost(); h != "" {
				m.preview.SetHost(h)
			} else if m.fieldIdx > 0 {
				m.fieldIdx = 0
			}
			return true
		}
		host := m.activeEditHost()
		if host == "" {
			return false
		}
		switch m.fieldIdx {
		case 1:
			ov := m.ensureHostOverride(host)
			ov.Preset = cycleOption(append([]string{""}, PresetOptions...), ov.Preset, delta)
			ov.Layout.Rows = nil
			ov.Layout.Narrow.Rows = nil
			ov.Layout.Narrow.HideSegments = nil
			ov.ExplicitWideRows = false
			ov.ExplicitNarrowRows = false
			ov.ExplicitHideSegments = false
			m.cleanupHostOverride(host)
			m.preview.SetHost(host)
			m.recomputeDirty()
			return true
		case 2:
			ov := m.ensureHostOverride(host)
			ov.Theme.Icons = cycleOption(append([]string{""}, IconOptions...), ov.Theme.Icons, delta)
			m.cleanupHostOverride(host)
			m.preview.SetHost(host)
			m.recomputeDirty()
			return true
		case 3:
			ov := m.ensureHostOverride(host)
			ov.Metrics.Default.BarStyle = cycleOption(append([]string{""}, BarStyleOptions...), ov.Metrics.Default.BarStyle, delta)
			m.cleanupHostOverride(host)
			m.preview.SetHost(host)
			m.recomputeDirty()
			return true
		case 4:
			if key == "enter" || key == " " || key == "space" {
				delete(m.draft.HostOverrides, host)
				if len(m.draft.HostOverrides) == 0 {
					m.draft.HostOverrides = nil
				}
				m.recomputeDirty()
				return true
			}
		}
	}
	return false
}

// ── Section 7: Global Custom Segments (Locked in --project per ADR-0003) ───────

func (m *StudioModel) sortedCustomKeys() []string {
	if len(m.draft.CustomSegments) == 0 {
		return nil
	}
	keys := make([]string, 0, len(m.draft.CustomSegments))
	for k := range m.draft.CustomSegments {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func pruneModuleFromRows(rows []config.RowSpec, target string) []config.RowSpec {
	for i := range rows {
		if len(rows[i].Left) > 0 {
			var next []string
			for _, id := range rows[i].Left {
				if id != target {
					next = append(next, id)
				}
			}
			rows[i].Left = next
		}
		if len(rows[i].Right) > 0 {
			var next []string
			for _, id := range rows[i].Right {
				if id != target {
					next = append(next, id)
				}
			}
			rows[i].Right = next
		}
	}
	return rows
}

func pruneModuleFromProfile(p *config.Profile, target string) {
	if p == nil {
		return
	}
	if len(p.Layout.Rows) > 0 {
		p.Layout.Rows = pruneModuleFromRows(p.Layout.Rows, target)
	}
	if len(p.Layout.Narrow.Rows) > 0 {
		p.Layout.Narrow.Rows = pruneModuleFromRows(p.Layout.Narrow.Rows, target)
	}
	if len(p.Layout.Narrow.HideSegments) > 0 {
		next := make([]string, 0, len(p.Layout.Narrow.HideSegments))
		for _, id := range p.Layout.Narrow.HideSegments {
			if id != target {
				next = append(next, id)
			}
		}
		p.Layout.Narrow.HideSegments = next
	}
}

func (m *StudioModel) pruneCustomSegmentFromLayouts(name string) {
	target := "custom:" + name
	pruneModuleFromProfile(&m.draft, target)
	for h, ov := range m.draft.HostOverrides {
		if ov != nil {
			pruneModuleFromProfile(ov, target)
			m.cleanupHostOverride(h)
		}
	}
}

func (m *StudioModel) renderSection7(editorW int) string {
	tr := m.deps.Translator
	loc := m.locale
	boxW := editorW
	if boxW < 1 {
		boxW = 1
	}

	if m.opts.Project {
		banner := m.styles.Warn.Render("🔒 "+tText(tr, loc, "tui.project_lock.title", "Security Policy Lock (ADR-0003)")) +
			"\n" + tText(tr, loc, "tui.project_lock.body", "Workspace .agent-hud.jsonc cannot define or modify customSegments.")
		if boxW <= m.styles.LockBanner.GetHorizontalFrameSize() {
			return clipLineVisible(m.styles.Warn.Render("🔒 ADR-0003"), boxW) + "\n"
		}
		return m.styles.LockBanner.Width(boxW).Render(banner) + "\n"
	}

	keys := m.sortedCustomKeys()
	var lines []string
	lines = append(lines, m.renderFormRow(
		tText(tr, loc, "tui.field.custom_segments", "Custom Command Segments"),
		"customSegments",
		[]string{
			m.chipStyled("[n] "+tText(tr, loc, "tui.opt.add_custom", "+ Add Custom Segment"), false),
			m.chipStyled("[x/Del] "+tText(tr, loc, "tui.opt.del_custom", "Delete Selected"), false),
			m.chipStyled(tText(tr, loc, "tui.custom.actions_hint", "[←/→] Field  [Enter] Edit  [n] Add  [x/Del] Delete"), false),
		},
		editorW,
		false,
	))

	if len(keys) == 0 {
		lines = append(lines, m.styles.Muted.Render("  "+tText(tr, loc, "tui.custom.empty", "(no custom segments defined — press [n] to add)")))
		return strings.Join(lines, "\n")
	}

	subProps := []string{"command", "label", "timeoutMs", "cacheTTLMs"}
	for i, k := range keys {
		seg := m.draft.CustomSegments[k]
		isRow := m.fieldIdx == i
		chips := []string{
			m.chipStyled(fmt.Sprintf("command=%q", seg.Command), isRow && m.customSubField == 0),
			m.chipStyled(fmt.Sprintf("label=%q", seg.Label), isRow && m.customSubField == 1),
			m.chipStyled(fmt.Sprintf("timeoutMs=%d", seg.TimeoutMs), isRow && m.customSubField == 2),
			m.chipStyled(fmt.Sprintf("cacheTTLMs=%d", seg.CacheTTLMs), isRow && m.customSubField == 3),
		}
		prop := "customSegments." + k
		if isRow && m.customSubField >= 0 && m.customSubField < len(subProps) {
			prop += "." + subProps[m.customSubField]
		}
		lines = append(lines, m.renderFormRow(
			fmt.Sprintf("custom:%s", k),
			prop,
			chips,
			editorW,
			isRow,
		))
	}
	return strings.Join(lines, "")
}

func (m *StudioModel) handleSection7Key(key string) bool {
	// Hard ADR-0003 guard: --project MUST NEVER add, edit, or delete customSegments.
	if m.opts.Project {
		return false
	}
	keys := m.sortedCustomKeys()
	switch key {
	case "up", "k":
		if m.fieldIdx > 0 {
			m.fieldIdx--
		}
		return true
	case "down", "j":
		if m.fieldIdx+1 < len(keys) {
			m.fieldIdx++
		}
		return true
	case "left":
		if m.customSubField > 0 {
			m.customSubField--
		}
		return true
	case "right", "l":
		if m.customSubField < 3 {
			m.customSubField++
		}
		return true
	case "n":
		if m.draft.CustomSegments == nil {
			m.draft.CustomSegments = make(map[string]config.CustomSegmentSpec)
		}
		var name string
		for i := 1; ; i++ {
			cand := fmt.Sprintf("custom%d", i)
			if _, exists := m.draft.CustomSegments[cand]; !exists {
				name = cand
				break
			}
		}
		m.draft.CustomSegments[name] = config.CustomSegmentSpec{
			Command:    "echo ok",
			TimeoutMs:  500,
			CacheTTLMs: 5000,
			Label:      name,
		}
		for idx, k := range m.sortedCustomKeys() {
			if k == name {
				m.fieldIdx = idx
				break
			}
		}
		m.customSubField = 0
		m.recomputeDirty()
		m.startTextEdit("custom_cmd:"+name, "customSegments."+name+".command", "echo ok")
		return true
	case "x", "delete", "backspace":
		if m.fieldIdx >= 0 && m.fieldIdx < len(keys) {
			k := keys[m.fieldIdx]
			delete(m.draft.CustomSegments, k)
			if len(m.draft.CustomSegments) == 0 {
				m.draft.CustomSegments = nil
			}
			m.pruneCustomSegmentFromLayouts(k)
			if m.fieldIdx > 0 && m.fieldIdx >= len(m.draft.CustomSegments) {
				m.fieldIdx--
			}
			m.recomputeDirty()
			return true
		}
	case "enter":
		if m.fieldIdx >= 0 && m.fieldIdx < len(keys) {
			k := keys[m.fieldIdx]
			seg := m.draft.CustomSegments[k]
			switch m.customSubField {
			case 0:
				m.startTextEdit("custom_cmd:"+k, "customSegments."+k+".command", seg.Command)
			case 1:
				m.startTextEdit("custom_label:"+k, "customSegments."+k+".label", seg.Label)
			case 2:
				m.startTextEdit("custom_timeout:"+k, "customSegments."+k+".timeoutMs", strconv.Itoa(seg.TimeoutMs))
			case 3:
				m.startTextEdit("custom_ttl:"+k, "customSegments."+k+".cacheTTLMs", strconv.Itoa(seg.CacheTTLMs))
			}
			return true
		}
	}
	return false
}

// ── Inline Text Input Commit & Validation ──────────────────────────────────────

func (m *StudioModel) commitTextEdit(val string) error {
	target := m.editTarget
	trimmed := strings.TrimSpace(val)

	switch {
	case target == "barFilled":
		m.mutateCurrentMetricSpec(func(s *config.MetricDisplaySpec) { s.BarFilled = val })
		return nil
	case target == "barEmpty":
		m.mutateCurrentMetricSpec(func(s *config.MetricDisplaySpec) { s.BarEmpty = val })
		return nil
	case target == "separator":
		m.mutateEditTarget(func(p *config.Profile) { p.Theme.Separator = val })
		return nil
	case strings.HasPrefix(target, "color:"):
		slot := strings.TrimPrefix(target, "color:")
		if trimmed != "" {
			if err := config.ValidateColor(trimmed); err != nil {
				return err
			}
		}
		m.setColorSlot(slot, trimmed)
		return nil
	case target == "fxRateCNY":
		f, err := strconv.ParseFloat(trimmed, 64)
		if err != nil || math.IsNaN(f) || math.IsInf(f, 0) || f <= 0 {
			return fmt.Errorf("cost.fxRateCNY must be a finite number > 0")
		}
		m.mutateEditTarget(func(p *config.Profile) { p.Cost.FXRateCNY = f })
		return nil
	case strings.HasPrefix(target, "custom_cmd:"):
		if m.opts.Project {
			return fmt.Errorf("ADR-0003: workspace config cannot modify customSegments")
		}
		if trimmed == "" {
			return fmt.Errorf("custom segment command must not be empty")
		}
		name := strings.TrimPrefix(target, "custom_cmd:")
		if seg, ok := m.draft.CustomSegments[name]; ok {
			seg.Command = trimmed
			m.draft.CustomSegments[name] = seg
			m.recomputeDirty()
		}
		return nil
	case strings.HasPrefix(target, "custom_label:"):
		if m.opts.Project {
			return fmt.Errorf("ADR-0003: workspace config cannot modify customSegments")
		}
		name := strings.TrimPrefix(target, "custom_label:")
		if seg, ok := m.draft.CustomSegments[name]; ok {
			seg.Label = trimmed
			m.draft.CustomSegments[name] = seg
			m.recomputeDirty()
		}
		return nil
	case strings.HasPrefix(target, "custom_timeout:"):
		if m.opts.Project {
			return fmt.Errorf("ADR-0003: workspace config cannot modify customSegments")
		}
		n, err := strconv.Atoi(trimmed)
		if err != nil || n < 50 || n > 5000 {
			return fmt.Errorf("timeoutMs must be an integer between 50 and 5000")
		}
		name := strings.TrimPrefix(target, "custom_timeout:")
		if seg, ok := m.draft.CustomSegments[name]; ok {
			seg.TimeoutMs = n
			m.draft.CustomSegments[name] = seg
			m.recomputeDirty()
		}
		return nil
	case strings.HasPrefix(target, "custom_ttl:"):
		if m.opts.Project {
			return fmt.Errorf("ADR-0003: workspace config cannot modify customSegments")
		}
		n, err := strconv.Atoi(trimmed)
		if err != nil || n < 0 || n > 300000 {
			return fmt.Errorf("cacheTTLMs must be an integer between 0 and 300000")
		}
		name := strings.TrimPrefix(target, "custom_ttl:")
		if seg, ok := m.draft.CustomSegments[name]; ok {
			seg.CacheTTLMs = n
			m.draft.CustomSegments[name] = seg
			m.recomputeDirty()
		}
		return nil
	}
	return nil
}

func cycleOption(opts []string, cur string, delta int) string {
	if len(opts) == 0 {
		return cur
	}
	idx := 0
	for i, o := range opts {
		if o == cur {
			idx = i
			break
		}
	}
	next := (idx + delta) % len(opts)
	if next < 0 {
		next += len(opts)
	}
	return opts[next]
}
