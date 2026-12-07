package tui

import (
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/rivo/uniseg"

	"github.com/maverick/agent-hud/internal/domain/config"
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

	// Narrow terminal (<90 cols): uniformly stack ALL fields vertically so no mixed 1-row/2-row rhythm occurs.
	if m.width > 0 && m.width < 90 {
		optW := editorW - 4
		if optW < 24 {
			optW = 24
		}
		wrapped := wrapChipLines(optionChips, optW)
		var out []string
		out = append(out, marker+lblStyle.Render(label))
		out = append(out, "  "+m.styles.FieldProp.Render(propPath))
		for _, line := range wrapped {
			out = append(out, "  "+line)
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
	if rightColW < 24 {
		rightColW = 24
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
	if maxW < 20 {
		maxW = 20
	}
	var lines []string
	var cur strings.Builder
	curW := 0
	for _, ch := range chips {
		w := uniseg.StringWidth(stripANSISeq(ch))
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

	curPreset := m.draft.Preset
	if curPreset == "" {
		curPreset = "full"
	}
	var presetChips []string
	for _, p := range PresetOptions {
		lbl := fmt.Sprintf("%s (%s)", tText(tr, loc, "tui.opt.preset."+p, p), p)
		presetChips = append(presetChips, m.chipStyled(lbl, curPreset == p))
	}

	curLocale := m.draft.Locale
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

	curHUDLocale := m.draft.HUDLocale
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
		m.renderFormRow(tText(tr, loc, "tui.field.preset", "Layout Preset"), "preset", presetChips, editorW, m.fieldIdx == 0),
		m.renderFormRow(tText(tr, loc, "tui.field.locale", "UI Language"), "locale", localeChips, editorW, m.fieldIdx == 1),
		m.renderFormRow(tText(tr, loc, "tui.field.hud_locale", "HUD Short-Label Language"), "hudLocale", hudChips, editorW, m.fieldIdx == 2),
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
		switch m.fieldIdx {
		case 0: // preset
			cur := m.draft.Preset
			if cur == "" {
				cur = "full"
			}
			m.draft.Preset = cycleOption(PresetOptions, cur, delta)
			m.recomputeDirty()
			return true
		case 1: // locale
			cur := m.draft.Locale
			if cur == "" {
				cur = "auto"
			}
			m.draft.Locale = cycleOption(LocaleOptions, cur, delta)
			m.refreshLocale()
			m.recomputeDirty()
			return true
		case 2: // hudLocale
			cur := m.draft.HUDLocale
			if cur == "" {
				cur = "inherit"
			}
			m.draft.HUDLocale = cycleOption(HUDLocaleOptions, cur, delta)
			m.recomputeDirty()
			return true
		case 3: // open setup wizard
			if key == "enter" || key == " " || key == "space" {
				m.openWizard = true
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
	if scope == "default" {
		return m.draft.Metrics.Default
	}
	if m.draft.Metrics.Modules != nil {
		return m.draft.Metrics.Modules[scope]
	}
	return config.MetricDisplaySpec{}
}

func (m *StudioModel) mutateCurrentMetricSpec(fn func(spec *config.MetricDisplaySpec)) {
	scope := m.activeMetricScope()
	if scope == "default" {
		fn(&m.draft.Metrics.Default)
	} else {
		if m.draft.Metrics.Modules == nil {
			m.draft.Metrics.Modules = make(map[string]config.MetricDisplaySpec)
		}
		spec := m.draft.Metrics.Modules[scope]
		fn(&spec)
		m.draft.Metrics.Modules[scope] = spec
	}
	m.recomputeDirty()
}

func (m *StudioModel) metricPropPrefix() string {
	scope := m.activeMetricScope()
	if scope == "default" {
		return "metrics.default"
	}
	return "metrics.modules." + scope
}

func (m *StudioModel) renderSection3(editorW int) string {
	tr := m.deps.Translator
	loc := m.locale
	scope := m.activeMetricScope()
	spec := m.currentMetricSpec()
	prefix := m.metricPropPrefix()

	var scopeChips []string
	for _, sc := range MetricScopes {
		lbl := tText(tr, loc, "tui.opt.metric_default", "Global Default") + " (default)"
		if sc != "default" {
			lbl = fmt.Sprintf("%s (%s)", moduleDisplayName(tr, loc, sc), sc)
			if modSpec, ok := m.draft.Metrics.Modules[sc]; ok && modSpec != (config.MetricDisplaySpec{}) {
				lbl = "● " + lbl
			}
		}
		scopeChips = append(scopeChips, m.chipStyled(lbl, sc == scope))
	}

	valOpts := ValueFormatOptions
	if scope != "default" {
		valOpts = append([]string{""}, ValueFormatOptions...)
	}
	var valChips []string
	for _, opt := range valOpts {
		lbl := tText(tr, loc, "tui.opt.inherit", "Inherit") + " (inherit)"
		if opt != "" {
			lbl = fmt.Sprintf("%s (%s)", tText(tr, loc, "tui.opt.val."+opt, opt), opt)
		}
		active := spec.ValueFormat == opt || (scope == "default" && spec.ValueFormat == "" && opt == "both")
		valChips = append(valChips, m.chipStyled(lbl, active))
	}

	barOpts := BarStyleOptions
	if scope != "default" {
		barOpts = append([]string{""}, BarStyleOptions...)
	}
	var barChips []string
	for _, opt := range barOpts {
		lbl := tText(tr, loc, "tui.opt.inherit", "Inherit") + " (inherit)"
		if opt != "" {
			lbl = fmt.Sprintf("%s (%s)", tText(tr, loc, "tui.opt.bar."+opt, opt), opt)
		}
		active := spec.BarStyle == opt || (scope == "default" && spec.BarStyle == "" && opt == "bar")
		barChips = append(barChips, m.chipStyled(lbl, active))
	}

	bw := spec.BarWidth
	bwLbl := fmt.Sprintf("%d", bw)
	if bw == 0 {
		bwLbl = tText(tr, loc, "tui.opt.inherit", "Inherit") + " (10)"
	}
	nbw := spec.NarrowBarWidth
	nbwLbl := fmt.Sprintf("%d", nbw)
	if nbw == 0 {
		nbwLbl = tText(tr, loc, "tui.opt.inherit", "Inherit") + " (5)"
	}

	filledLbl := spec.BarFilled
	if filledLbl == "" {
		filledLbl = tText(tr, loc, "tui.opt.inherit", "Default") + " (█ / ▰)"
	}
	emptyLbl := spec.BarEmpty
	if emptyLbl == "" {
		emptyLbl = tText(tr, loc, "tui.opt.inherit", "Default") + " (░ / ▱)"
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
			if scope != "default" {
				opts = append([]string{""}, ValueFormatOptions...)
			}
			m.mutateCurrentMetricSpec(func(s *config.MetricDisplaySpec) {
				cur := s.ValueFormat
				if scope == "default" && cur == "" {
					cur = "both"
				}
				s.ValueFormat = cycleOption(opts, cur, delta)
			})
			return true
		case 2: // barStyle
			opts := BarStyleOptions
			if scope != "default" {
				opts = append([]string{""}, BarStyleOptions...)
			}
			m.mutateCurrentMetricSpec(func(s *config.MetricDisplaySpec) {
				cur := s.BarStyle
				if scope == "default" && cur == "" {
					cur = "bar"
				}
				s.BarStyle = cycleOption(opts, cur, delta)
			})
			return true
		case 3: // barWidth 1..40
			m.mutateCurrentMetricSpec(func(s *config.MetricDisplaySpec) {
				w := s.BarWidth
				if w == 0 {
					w = 10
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
			m.mutateCurrentMetricSpec(func(s *config.MetricDisplaySpec) {
				w := s.NarrowBarWidth
				if w == 0 {
					w = 5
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
			glyphs := []string{"", "█", "▰", "▓", "#", "="}
			m.mutateCurrentMetricSpec(func(s *config.MetricDisplaySpec) {
				s.BarFilled = cycleOption(glyphs, s.BarFilled, delta)
			})
			return true
		case 6: // barEmpty
			if key == "enter" {
				m.startTextEdit("barEmpty", m.metricPropPrefix()+".barEmpty", m.currentMetricSpec().BarEmpty)
				return true
			}
			glyphs := []string{"", "░", "▱", "·", "-", "."}
			m.mutateCurrentMetricSpec(func(s *config.MetricDisplaySpec) {
				s.BarEmpty = cycleOption(glyphs, s.BarEmpty, delta)
			})
			return true
		case 7: // reset module override
			if scope != "default" && (key == "enter" || key == " " || key == "space") {
				delete(m.draft.Metrics.Modules, scope)
				if len(m.draft.Metrics.Modules) == 0 {
					m.draft.Metrics.Modules = nil
				}
				m.recomputeDirty()
				return true
			}
		}
	}
	return false
}

// ── Section 4: Theme & 10 Semantic Colors ──────────────────────────────────────

func (m *StudioModel) getColorSlot(slot string) string {
	c := m.draft.Theme.Colors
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
	c := &m.draft.Theme.Colors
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
	m.recomputeDirty()
}

func (m *StudioModel) renderSection4(editorW int) string {
	tr := m.deps.Translator
	loc := m.locale
	effTheme := m.draft.EffectiveTheme()

	var iconChips []string
	for _, ic := range IconOptions {
		lbl := fmt.Sprintf("%s (%s)", tText(tr, loc, "tui.opt.icons."+ic, ic), ic)
		iconChips = append(iconChips, m.chipStyled(lbl, effTheme.Icons == ic))
	}

	var sepChips []string
	for _, sep := range SeparatorPresets {
		sepChips = append(sepChips, m.chipStyled(fmt.Sprintf("%q", sep), effTheme.Separator == sep))
	}
	sepChips = append(sepChips, m.chipStyled("[Enter] Custom", false))

	var rows []string
	rows = append(rows, m.renderFormRow(tText(tr, loc, "tui.field.icons", "Icon Style"), "theme.icons", iconChips, editorW, m.fieldIdx == 0))
	rows = append(rows, m.renderFormRow(tText(tr, loc, "tui.field.separator", "Separator"), "theme.separator", sepChips, editorW, m.fieldIdx == 1))

	defColors := config.DefaultTheme().Colors
	defValFor := func(slot string) string {
		switch slot {
		case "ok":
			return defColors.OK
		case "warn":
			return defColors.Warn
		case "critical":
			return defColors.Critical
		case "model":
			return defColors.Model
		case "project":
			return defColors.Project
		case "git":
			return defColors.Git
		case "muted":
			return defColors.Muted
		case "accent":
			return defColors.Accent
		case "separator":
			return defColors.Separator
		case "number":
			return defColors.Number
		}
		return "default"
	}

	for i, slot := range ColorSlots {
		val := m.getColorSlot(slot)
		eff := val
		if eff == "" {
			eff = defValFor(slot)
		}
		swatch := "■"
		if !m.styles.NoColor {
			swatch = m.styles.FieldLabel.Foreground(resolveSwatchColor(eff)).Render("■")
		}
		display := fmt.Sprintf("%s %s [←/→ · Enter]", swatch, eff)
		rows = append(rows, m.renderFormRow(
			colorSlotDisplayName(tr, loc, slot),
			"theme.colors."+slot,
			[]string{m.chipStyled(display, m.fieldIdx == i+2)},
			editorW,
			m.fieldIdx == i+2,
		))
	}
	return strings.Join(rows, "")
}

func (m *StudioModel) handleSection4Key(key string) bool {
	maxField := len(ColorSlots) + 1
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
		if m.fieldIdx == 0 {
			cur := m.draft.EffectiveTheme().Icons
			m.draft.Theme.Icons = cycleOption(IconOptions, cur, delta)
			m.recomputeDirty()
			return true
		}
		if m.fieldIdx == 1 {
			if key == "enter" {
				m.startTextEdit("separator", "theme.separator", m.draft.EffectiveTheme().Separator)
				return true
			}
			cur := m.draft.EffectiveTheme().Separator
			m.draft.Theme.Separator = cycleOption(SeparatorPresets, cur, delta)
			m.recomputeDirty()
			return true
		}
		slotIdx := m.fieldIdx - 2
		if slotIdx >= 0 && slotIdx < len(ColorSlots) {
			slot := ColorSlots[slotIdx]
			if key == "enter" {
				m.startTextEdit("color:"+slot, "theme.colors."+slot, m.getColorSlot(slot))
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
	effTh := m.draft.EffectiveThresholds()

	curCurrency := m.draft.Cost.Currency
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

	fx := m.draft.Cost.FXRateCNY
	if fx <= 0 {
		fx = 7.2
	}
	onLbl := tText(tr, loc, "tui.opt.bool.on", "Enabled") + " (true)"
	offLbl := tText(tr, loc, "tui.opt.bool.off", "Disabled") + " (false)"

	return strings.Join([]string{
		m.renderFormRow(tText(tr, loc, "tui.field.thresh_context", "Context Warn %"), "thresholds.context.warn",
			[]string{m.chipStyled(fmt.Sprintf("%.0f%% [←/→]", effTh.Context.Warn), m.fieldIdx == 0)}, editorW, m.fieldIdx == 0),
		m.renderFormRow(tText(tr, loc, "tui.field.thresh_context", "Context Critical %"), "thresholds.context.critical",
			[]string{m.chipStyled(fmt.Sprintf("%.0f%% [←/→]", effTh.Context.Critical), m.fieldIdx == 1)}, editorW, m.fieldIdx == 1),
		m.renderFormRow(tText(tr, loc, "tui.field.thresh_quota", "Quota Warn %"), "thresholds.quota.warn",
			[]string{m.chipStyled(fmt.Sprintf("%.0f%% [←/→]", effTh.Quota.Warn), m.fieldIdx == 2)}, editorW, m.fieldIdx == 2),
		m.renderFormRow(tText(tr, loc, "tui.field.thresh_quota", "Quota Critical %"), "thresholds.quota.critical",
			[]string{m.chipStyled(fmt.Sprintf("%.0f%% [←/→]", effTh.Quota.Critical), m.fieldIdx == 3)}, editorW, m.fieldIdx == 3),
		m.renderFormRow(tText(tr, loc, "tui.field.thresh_memory", "Memory Warn %"), "thresholds.memory.warn",
			[]string{m.chipStyled(fmt.Sprintf("%.0f%% [←/→]", effTh.Memory.Warn), m.fieldIdx == 4)}, editorW, m.fieldIdx == 4),
		m.renderFormRow(tText(tr, loc, "tui.field.thresh_memory", "Memory Critical %"), "thresholds.memory.critical",
			[]string{m.chipStyled(fmt.Sprintf("%.0f%% [←/→]", effTh.Memory.Critical), m.fieldIdx == 5)}, editorW, m.fieldIdx == 5),
		m.renderFormRow(tText(tr, loc, "tui.field.currency", "Currency"), "cost.currency", currChips, editorW, m.fieldIdx == 6),
		m.renderFormRow(tText(tr, loc, "tui.field.fx_rate", "USD -> CNY Rate"), "cost.fxRateCNY",
			[]string{m.chipStyled(fmt.Sprintf("%.2f [←/→ · Enter]", fx), m.fieldIdx == 7)}, editorW, m.fieldIdx == 7),
		m.renderFormRow(tText(tr, loc, "tui.field.show_daily", "Show Daily Spend"), "cost.showDaily",
			[]string{m.chipStyled(onLbl, m.draft.ShowDailyEnabled()), m.chipStyled(offLbl, !m.draft.ShowDailyEnabled())}, editorW, m.fieldIdx == 8),
		m.renderFormRow(tText(tr, loc, "tui.field.show_weekly", "Show Weekly Spend"), "cost.showWeekly",
			[]string{m.chipStyled(onLbl, m.draft.ShowWeeklyEnabled()), m.chipStyled(offLbl, !m.draft.ShowWeeklyEnabled())}, editorW, m.fieldIdx == 9),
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
		if warn < 0 {
			warn = 0
		}
		if warn > crit {
			warn = crit
		}
		pair.Warn = warn
	}
	m.recomputeDirty()
}

func (m *StudioModel) handleSection5Key(key string) bool {
	switch key {
	case "up", "k":
		if m.fieldIdx > 0 {
			m.fieldIdx--
		}
		return true
	case "down", "j":
		if m.fieldIdx < 9 {
			m.fieldIdx++
		}
		return true
	case "left", "right", "enter", " ", "space":
		delta := 1
		if key == "left" {
			delta = -1
		}
		eff := m.draft.EffectiveThresholds()
		switch m.fieldIdx {
		case 0:
			m.adjustThreshold(&m.draft.Thresholds.Context, eff.Context, false, float64(delta*5))
			return true
		case 1:
			m.adjustThreshold(&m.draft.Thresholds.Context, eff.Context, true, float64(delta*5))
			return true
		case 2:
			m.adjustThreshold(&m.draft.Thresholds.Quota, eff.Quota, false, float64(delta*5))
			return true
		case 3:
			m.adjustThreshold(&m.draft.Thresholds.Quota, eff.Quota, true, float64(delta*5))
			return true
		case 4:
			m.adjustThreshold(&m.draft.Thresholds.Memory, eff.Memory, false, float64(delta*5))
			return true
		case 5:
			m.adjustThreshold(&m.draft.Thresholds.Memory, eff.Memory, true, float64(delta*5))
			return true
		case 6:
			cur := m.draft.Cost.Currency
			if cur == "" {
				cur = "$"
			}
			m.draft.Cost.Currency = cycleOption(CurrencyOptions, cur, delta)
			m.recomputeDirty()
			return true
		case 7:
			if key == "enter" {
				fx := m.draft.Cost.FXRateCNY
				if fx <= 0 {
					fx = 7.2
				}
				m.startTextEdit("fxRateCNY", "cost.fxRateCNY", fmt.Sprintf("%.2f", fx))
				return true
			}
			fx := m.draft.Cost.FXRateCNY
			if fx <= 0 {
				fx = 7.2
			}
			fx += float64(delta) * 0.1
			if fx < 0.1 {
				fx = 0.1
			}
			m.draft.Cost.FXRateCNY = fx
			m.recomputeDirty()
			return true
		case 8:
			v := !m.draft.ShowDailyEnabled()
			m.draft.Cost.ShowDaily = &v
			m.recomputeDirty()
			return true
		case 9:
			v := !m.draft.ShowWeeklyEnabled()
			m.draft.Cost.ShowWeekly = &v
			m.recomputeDirty()
			return true
		}
	}
	return false
}

// ── Section 6: Per-Host Overrides ──────────────────────────────────────────────

func (m *StudioModel) activeHostOverrideID() string {
	if m.hostOverrideIdx < 0 || m.hostOverrideIdx >= len(SupportedHosts) {
		return "claude"
	}
	return SupportedHosts[m.hostOverrideIdx]
}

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
	host := m.activeHostOverrideID()
	ov := m.getHostOverride(host)
	prefix := "hostOverrides." + host

	var hostChips []string
	for _, h := range SupportedHosts {
		lbl := h
		if sub := m.getHostOverride(h); sub != nil {
			lbl = "● " + h
		}
		hostChips = append(hostChips, m.chipStyled(lbl, h == host))
	}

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

	return strings.Join([]string{
		m.renderFormRow(tText(tr, loc, "tui.field.host_target", "Active Host Layer"), prefix, hostChips, editorW, m.fieldIdx == 0),
		m.renderFormRow(tText(tr, loc, "tui.field.host_override_preset", "Host Preset Override"), prefix+".preset", pChips, editorW, m.fieldIdx == 1),
		m.renderFormRow(tText(tr, loc, "tui.field.host_override_icons", "Host Icon Override"), prefix+".theme.icons", iChips, editorW, m.fieldIdx == 2),
		m.renderFormRow(tText(tr, loc, "tui.field.host_override_bar", "Host Bar Style Override"), prefix+".metrics.default.barStyle", bChips, editorW, m.fieldIdx == 3),
		m.renderFormRow(tText(tr, loc, "tui.field.host_override_clear", "Clear Host Override"), prefix,
			[]string{m.chipStyled("× "+tText(tr, loc, "tui.field.host_override_clear", "Clear Host Override"), m.fieldIdx == 4)},
			editorW, m.fieldIdx == 4),
	}, "")
}

func (m *StudioModel) handleSection6Key(key string) bool {
	switch key {
	case "up", "k":
		if m.fieldIdx > 0 {
			m.fieldIdx--
		}
		return true
	case "down", "j":
		if m.fieldIdx < 4 {
			m.fieldIdx++
		}
		return true
	case "left", "right", "enter", " ", "space":
		delta := 1
		if key == "left" {
			delta = -1
		}
		host := m.activeHostOverrideID()
		switch m.fieldIdx {
		case 0:
			m.hostOverrideIdx = (m.hostOverrideIdx + delta + len(SupportedHosts)) % len(SupportedHosts)
			m.preview.SetHost(m.activeHostOverrideID())
			return true
		case 1:
			ov := m.ensureHostOverride(host)
			ov.Preset = cycleOption(append([]string{""}, PresetOptions...), ov.Preset, delta)
			m.preview.SetHost(host)
			m.recomputeDirty()
			return true
		case 2:
			ov := m.ensureHostOverride(host)
			ov.Theme.Icons = cycleOption(append([]string{""}, IconOptions...), ov.Theme.Icons, delta)
			m.preview.SetHost(host)
			m.recomputeDirty()
			return true
		case 3:
			ov := m.ensureHostOverride(host)
			ov.Metrics.Default.BarStyle = cycleOption(append([]string{""}, BarStyleOptions...), ov.Metrics.Default.BarStyle, delta)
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

func (m *StudioModel) renderSection7(editorW int) string {
	tr := m.deps.Translator
	loc := m.locale
	boxW := editorW - 2
	if boxW < 36 {
		boxW = 36
	}

	if m.opts.Project {
		banner := m.styles.Warn.Render("🔒 "+tText(tr, loc, "tui.project_lock.title", "Security Policy Lock (ADR-0003)")) +
			"\n" + tText(tr, loc, "tui.project_lock.body", "Workspace .agent-hud.jsonc cannot define or modify customSegments.")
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
			m.chipStyled("[Enter] Edit Command", false),
		},
		editorW,
		false,
	))

	if len(keys) == 0 {
		lines = append(lines, m.styles.Muted.Render("  (no custom segments defined — press [n] to add)"))
		return strings.Join(lines, "\n")
	}

	for i, k := range keys {
		seg := m.draft.CustomSegments[k]
		info := fmt.Sprintf("cmd=%q  label=%q  timeoutMs=%d  cacheTTLMs=%d", seg.Command, seg.Label, seg.TimeoutMs, seg.CacheTTLMs)
		lines = append(lines, m.renderFormRow(
			fmt.Sprintf("custom:%s", k),
			"customSegments."+k,
			[]string{m.chipStyled(info, m.fieldIdx == i)},
			editorW,
			m.fieldIdx == i,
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
	case "n":
		if m.draft.CustomSegments == nil {
			m.draft.CustomSegments = make(map[string]config.CustomSegmentSpec)
		}
		name := "custom1"
		for i := 1; i < 100; i++ {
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
		m.recomputeDirty()
		m.startTextEdit("custom_cmd:"+name, "customSegments."+name+".command", "echo ok")
		return true
	case "x", "delete", "backspace":
		if m.fieldIdx >= 0 && m.fieldIdx < len(keys) {
			delete(m.draft.CustomSegments, keys[m.fieldIdx])
			if len(m.draft.CustomSegments) == 0 {
				m.draft.CustomSegments = nil
			}
			if m.fieldIdx > 0 && m.fieldIdx >= len(m.draft.CustomSegments) {
				m.fieldIdx--
			}
			m.recomputeDirty()
			return true
		}
	case "enter":
		if m.fieldIdx >= 0 && m.fieldIdx < len(keys) {
			k := keys[m.fieldIdx]
			m.startTextEdit("custom_cmd:"+k, "customSegments."+k+".command", m.draft.CustomSegments[k].Command)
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
		m.draft.Theme.Separator = val
		m.recomputeDirty()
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
		if err != nil || f <= 0 {
			return fmt.Errorf("cost.fxRateCNY must be > 0")
		}
		m.draft.Cost.FXRateCNY = f
		m.recomputeDirty()
		return nil
	case strings.HasPrefix(target, "custom_cmd:"):
		if m.opts.Project {
			return fmt.Errorf("ADR-0003: workspace config cannot modify customSegments")
		}
		name := strings.TrimPrefix(target, "custom_cmd:")
		if seg, ok := m.draft.CustomSegments[name]; ok {
			seg.Command = trimmed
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
