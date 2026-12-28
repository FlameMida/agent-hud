package tui

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/huh/v2"
	"charm.land/lipgloss/v2"

	"github.com/FlameMida/agent-hud/internal/domain/config"
	"github.com/FlameMida/agent-hud/internal/port"
)

const wizardSchemaURL = "https://github.com/FlameMida/agent-hud/schemas/config.schema.json"

type filteringField interface {
	GetFiltering() bool
}

// WizardOptions configures the 5-step Huh v2 Setup Wizard.
type WizardOptions struct {
	CWD           string
	Locale        string
	BackupDir     string
	Env           map[string]string
	NoModifyPath  bool
	ReducedMotion bool
}

// WizardResult reports the outcome of running the Setup Wizard.
type WizardResult struct {
	Saved        bool
	OpenStudio   bool
	WiredHosts   []string
	BinaryResult *port.BinaryInstallResult
	PathResult   *port.PathConfigReport
}

// WizardModel embeds a 5-step Huh v2 form inside a Bubble Tea v2 shell featuring
// a live HUD preview strip, 5-language live switching, and explicit ForeignOwner confirmation.
type WizardModel struct {
	deps          Deps
	opts          WizardOptions
	styles        ThemeStyles
	reducedMotion bool

	width   int
	height  int
	stepIdx int // 0..4

	// Bound form values
	globalBaseline config.Profile // inherited existing global baseline (layout/theme/etc.) for live preview parity
	localeVal      string
	hudLocaleVal   string
	presetVal      string
	valueFmtVal    string
	barStyleVal    string
	iconsVal       string
	costEnabledVal bool
	currencyVal    string
	selectedHosts  []string

	// Embedded Huh v2 form + live preview
	form       *huh.Form
	formInit   tea.Cmd
	preview    PreviewDock
	hostChecks []port.HostCheck

	// Confirmation / completion state
	foreignConfirmOpen bool
	pendingForeign     []string
	result             WizardResult
	errMsg             string
	saveErr            error
}

// NewWizardModel inspects local hosts via DoctorUseCase (only pre-selecting Detected && !Wired && !ForeignOwner)
// and constructs the embedded 5-step Huh v2 Setup Wizard.
func NewWizardModel(deps Deps, opts WizardOptions) *WizardModel {
	reduced := opts.ReducedMotion || IsReducedMotion(opts.Env)
	initLocale := "en"
	reqLocale := strings.TrimSpace(opts.Locale)
	if reqLocale == "" {
		reqLocale = "auto"
	}
	if deps.Translator != nil {
		initLocale = deps.Translator.ResolveLocale(reqLocale, opts.Env)
	} else if reqLocale != "auto" {
		initLocale = reqLocale
	}

	m := &WizardModel{
		deps:          deps,
		opts:          opts,
		styles:        NewThemeStyles(opts.Env),
		reducedMotion: reduced,
		width:         120,
		height:        36,
		localeVal:     initLocale,
		hudLocaleVal:  "inherit",
		presetVal:     "full",
		valueFmtVal:   "both",
		barStyleVal:   "bar",
		iconsVal:      "unicode",
		currencyVal:   "$",
		preview:       NewPreviewDock(reduced),
	}

	// Load existing global profile baseline so live preview inherits global Layout & Theme
	// consistently with finalizeAndSave's merge behavior.
	if deps.Config != nil {
		if ed, err := deps.Config.LoadEditable(opts.CWD, false); err == nil {
			m.globalBaseline = config.CloneProfile(ed.Profile)
			m.costEnabledVal = m.globalBaseline.CostEnabled()
		}
	}

	// Inspect all 4 hosts via DoctorUseCase to determine real Detected / Wired / ForeignOwner state.
	if deps.Doctor != nil {
		if rep, err := deps.Doctor.Diagnose(context.Background(), "all", opts.CWD); err == nil {
			m.hostChecks = rep.Hosts
		}
	}
	if len(m.hostChecks) == 0 {
		for _, h := range SupportedHosts {
			m.hostChecks = append(m.hostChecks, port.HostCheck{Host: h})
		}
	}

	// Pre-select ONLY hosts that are Detected && !Wired && !ForeignOwner.
	for _, hc := range m.hostChecks {
		if hc.Detected && !hc.Wired && !hc.ForeignOwner {
			m.selectedHosts = append(m.selectedHosts, hc.Host)
		}
	}

	m.buildHuhForm()
	return m
}

func (m *WizardModel) resolvedLocale() string {
	if m.deps.Translator != nil {
		return m.deps.Translator.ResolveLocale(m.localeVal, m.opts.Env)
	}
	if m.localeVal == "" || m.localeVal == "auto" {
		return "en"
	}
	return m.localeVal
}

func (m *WizardModel) buildHuhForm() {
	m.buildHuhFormAtGroup(0)
}

func (m *WizardModel) buildHuhFormAtGroup(targetGroup int) {
	loc := m.resolvedLocale()
	tr := m.deps.Translator

	// Step 1: UI Language & HUD Short-Label Language (locale, hudLocale)
	localeSelect := huh.NewSelect[string]().
		Key("locale").
		Title(tText(tr, loc, "tui.field.locale", "UI Language")+"  [locale]").
		Description(tText(tr, loc, "wizard.step.1.desc", "Select UI language and HUD short-label language.")).
		Options(
			huh.NewOption("English (en)", "en"),
			huh.NewOption("简体中文 (zh-CN)", "zh-CN"),
			huh.NewOption("繁體中文 (zh-TW)", "zh-TW"),
			huh.NewOption("日本語 (ja)", "ja"),
			huh.NewOption("한국어 (ko)", "ko"),
			huh.NewOption(tText(tr, loc, "tui.opt.locale.auto", "Auto Detect")+" (auto)", "auto"),
		).
		Value(&m.localeVal)

	hudLocaleSelect := huh.NewSelect[string]().
		Key("hudLocale").
		Title(tText(tr, loc, "tui.field.hud_locale", "HUD Short-Label Language")+"  [hudLocale]").
		Options(
			huh.NewOption(tText(tr, loc, "tui.opt.locale.inherit", "Inherit UI Language")+" (inherit)", "inherit"),
			huh.NewOption("English (en)", "en"),
			huh.NewOption("简体中文 (zh-CN)", "zh-CN"),
			huh.NewOption("繁體中文 (zh-TW)", "zh-TW"),
			huh.NewOption("日本語 (ja)", "ja"),
			huh.NewOption("한국어 (ko)", "ko"),
		).
		Value(&m.hudLocaleVal)

	// Step 2: Layout Preset (preset)
	presetOpts := make([]huh.Option[string], 0, len(PresetOptions))
	for _, p := range PresetOptions {
		presetOpts = append(presetOpts, huh.NewOption(
			fmt.Sprintf("%s (%s)", tText(tr, loc, "tui.opt.preset."+p, p), p),
			p,
		))
	}
	presetSelect := huh.NewSelect[string]().
		Key("preset").
		Title(tText(tr, loc, "tui.field.preset", "Layout Preset") + "  [preset]").
		Description(tText(tr, loc, "wizard.step.2.desc", "Pick your starting layout density preset.")).
		Options(presetOpts...).
		Value(&m.presetVal)

	// Step 3: Orthogonal Metrics (metrics.default.valueFormat, metrics.default.barStyle)
	vfOpts := make([]huh.Option[string], 0, len(ValueFormatOptions))
	for _, vf := range ValueFormatOptions {
		vfOpts = append(vfOpts, huh.NewOption(
			fmt.Sprintf("%s (%s)", tText(tr, loc, "tui.opt.val."+vf, vf), vf),
			vf,
		))
	}
	valFmtSelect := huh.NewSelect[string]().
		Key("valueFormat").
		Title(tText(tr, loc, "tui.field.value_format", "Numeric Value Format") + "  [metrics.default.valueFormat]").
		Description(tText(tr, loc, "wizard.step.3.desc", "Choose orthogonal metric value display and progress bar style.")).
		Options(vfOpts...).
		Value(&m.valueFmtVal)

	bsOpts := make([]huh.Option[string], 0, len(BarStyleOptions))
	for _, bs := range BarStyleOptions {
		bsOpts = append(bsOpts, huh.NewOption(
			fmt.Sprintf("%s (%s)", tText(tr, loc, "tui.opt.bar."+bs, bs), bs),
			bs,
		))
	}
	barStyleSelect := huh.NewSelect[string]().
		Key("barStyle").
		Title(tText(tr, loc, "tui.field.bar_style", "Progress Bar Style") + "  [metrics.default.barStyle]").
		Options(bsOpts...).
		Value(&m.barStyleVal)

	// Step 4: Icons & Cost Currency (theme.icons, cost.currency) + inline [c] cost.enabled toggle.
	icOpts := make([]huh.Option[string], 0, len(IconOptions))
	for _, ic := range IconOptions {
		icOpts = append(icOpts, huh.NewOption(
			fmt.Sprintf("%s (%s)", tText(tr, loc, "tui.opt.icons."+ic, ic), ic),
			ic,
		))
	}
	iconsSelect := huh.NewSelect[string]().
		Key("icons").
		Title(tText(tr, loc, "tui.field.icons", "Icon Style") + "  [theme.icons]").
		Description(tText(tr, loc, "wizard.step.4.desc", "Pick icon set compatibility and offline spend currency.")).
		Options(icOpts...).
		Value(&m.iconsVal)

	costState := tText(tr, loc, "tui.opt.bool.off", "Disabled") + " (false)"
	if m.costEnabledVal {
		costState = tText(tr, loc, "tui.opt.bool.on", "Enabled") + " (true)"
	}
	currencySelect := huh.NewSelect[string]().
		Key("currency").
		Title(tText(tr, loc, "tui.field.currency", "Display Currency")+"  [cost.currency]").
		Description(fmt.Sprintf("%s [cost.enabled]: %s  ([c] toggle)", tText(tr, loc, "tui.field.cost_enabled", "Cost Tracking"), costState)).
		Options(
			huh.NewOption(tText(tr, loc, "tui.opt.currency.usd", "USD ($)"), "$"),
			huh.NewOption(tText(tr, loc, "tui.opt.currency.cny", "CNY (¥)"), "¥"),
			huh.NewOption(tText(tr, loc, "tui.opt.currency.both", "Dual ($/¥)"), "both"),
		).
		Value(&m.currencyVal)

	// Step 5: Optional Host Wiring (DoctorUseCase Detected / Wired / ForeignOwner)
	hostOpts := make([]huh.Option[string], 0, len(m.hostChecks))
	for _, hc := range m.hostChecks {
		status := tText(tr, loc, "wizard.host.not_detected", "Not installed")
		switch {
		case hc.Wired:
			status = tText(tr, loc, "wizard.host.wired", "Already wired")
		case hc.ForeignOwner:
			status = tText(tr, loc, "wizard.host.foreign", "Third-party statusLine detected")
		case hc.Detected:
			status = tText(tr, loc, "wizard.host.detected", "Detected")
		}
		label := fmt.Sprintf("%-6s · %s", hc.Host, status)
		if hc.SettingsPath != "" {
			label += " (" + hc.SettingsPath + ")"
		}
		hostOpts = append(hostOpts, huh.NewOption(label, hc.Host))
	}
	hostsMulti := huh.NewMultiSelect[string]().
		Key("hosts").
		Title(tText(tr, loc, "wizard.step.5", "Step 5/5 · Host Wiring")).
		Description(tText(tr, loc, "wizard.step.5.desc", "Optionally wire detected Agent CLI hosts.")).
		Options(hostOpts...).
		Height(len(hostOpts) + 2).
		Value(&m.selectedHosts)

	form := huh.NewForm(
		huh.NewGroup(localeSelect, hudLocaleSelect),
		huh.NewGroup(presetSelect),
		huh.NewGroup(valFmtSelect, barStyleSelect),
		huh.NewGroup(iconsSelect, currencySelect),
		huh.NewGroup(hostsMulti),
	).WithShowHelp(false)
	formW := maxInt(1, m.width-2)
	form = form.WithWidth(formW)
	formH := maxInt(1, m.height-14)
	form = form.WithHeight(formH)
	m.form = form
	m.formInit = m.form.Init()
	if targetGroup > 0 {
		m.stepIdx = targetGroup
		var cmds []tea.Cmd
		if m.formInit != nil {
			cmds = append(cmds, m.formInit)
		}
		for i := 0; i < targetGroup; i++ {
			if nextCmd := m.form.NextGroup(); nextCmd != nil {
				if msg := nextCmd(); msg != nil {
					mdl, follow := m.form.Update(msg)
					if f, ok := mdl.(*huh.Form); ok {
						m.form = f
					}
					if follow != nil {
						cmds = append(cmds, follow)
					}
				}
			}
		}
		if len(cmds) > 0 {
			m.formInit = tea.Batch(cmds...)
		}
	}
}

func (m *WizardModel) buildDraftProfile() config.Profile {
	draft := config.CloneProfile(m.globalBaseline)
	draft.Schema = wizardSchemaURL
	draft.Preset = m.presetVal
	draft.Locale = m.localeVal
	draft.HUDLocale = m.hudLocaleVal
	draft.Metrics.Default.ValueFormat = m.valueFmtVal
	draft.Metrics.Default.BarStyle = m.barStyleVal
	draft.Theme.Icons = m.iconsVal
	if m.costEnabledVal != draft.CostEnabled() {
		v := m.costEnabledVal
		draft.Cost.Enabled = &v
	}
	draft.Cost.Currency = m.currencyVal
	return draft
}

// SelectedHosts returns a copy of currently selected host IDs in Step 5.
func (m *WizardModel) SelectedHosts() []string {
	return append([]string(nil), m.selectedHosts...)
}

// SetSelectedHosts overrides the selected host IDs (for programmatic flows and tests).
func (m *WizardModel) SetSelectedHosts(hosts []string) {
	m.selectedHosts = append([]string(nil), hosts...)
}

// SetLocale updates the active wizard locale immediately (rebuilding dynamic Huh v2 bindings).
func (m *WizardModel) SetLocale(loc string) {
	m.localeVal = loc
	m.buildHuhForm()
}

// ForeignConfirmOpen reports whether the explicit third-party statusLine confirmation modal is visible.
func (m *WizardModel) ForeignConfirmOpen() bool {
	return m.foreignConfirmOpen
}

// Result returns the wizard's completion outcome.
func (m *WizardModel) Result() WizardResult {
	return m.result
}

// SubmitStep5ForTest triggers Step 5 submission logic directly for deterministic state-machine testing.
func (m *WizardModel) SubmitStep5ForTest() tea.Cmd {
	return m.handleStep5Submit()
}

// Init initializes the embedded Huh v2 form and optional gentle spinner tick.
func (m *WizardModel) Init() tea.Cmd {
	if m.reducedMotion {
		return m.formInit
	}
	return tea.Batch(m.formInit, scheduleAnimTick())
}

// Update handles Bubble Tea v2 messages and delegates form events to the embedded Huh v2 form.
func (m *WizardModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		if msg.Width > 0 {
			m.width = msg.Width
			if m.form != nil {
				m.form.WithWidth(maxInt(1, m.width-2))
			}
		}
		if msg.Height > 0 {
			m.height = msg.Height
			if m.form != nil {
				m.form.WithHeight(maxInt(1, m.height-14))
			}
		}
		return m, nil

	case animTickMsg:
		if m.reducedMotion {
			return m, nil
		}
		m.preview.Animator.Advance()
		return m, scheduleAnimTick()

	case tea.KeyPressMsg:
		key := msg.String()
		if key == "ctrl+c" {
			return m, tea.Quit
		}

		// Handle explicit ForeignOwner confirmation modal first.
		if m.foreignConfirmOpen {
			switch strings.ToLower(key) {
			case "y":
				m.foreignConfirmOpen = false
				if err := m.finalizeAndSave(true); err != nil {
					return m, nil
				}
				return m, tea.Quit
			case "n":
				m.foreignConfirmOpen = false
				if err := m.finalizeAndSave(false); err != nil {
					return m, nil
				}
				return m, tea.Quit
			case "esc":
				m.foreignConfirmOpen = false
				m.errMsg = ""
				m.saveErr = nil
				m.buildHuhFormAtGroup(4)
				return m, m.formInit
			}
			return m, nil
		}

		// Respect active Huh filter typing before intercepting global shortcuts.
		isFiltering := false
		if m.form != nil {
			if ff, ok := m.form.GetFocusedField().(filteringField); ok && ff.GetFiltering() {
				isFiltering = true
			}
		}

		// Shortcut 'c' on Step 4 toggles cost.enabled live without changing the 7-field form structure.
		if !isFiltering && key == "c" && m.stepIdx == 3 {
			m.costEnabledVal = !m.costEnabledVal
			m.buildHuhFormAtGroup(3)
			return m, m.formInit
		}
		// Shortcut 'g': skip directly to full Config Studio without saving config.
		if !isFiltering && key == "g" {
			m.result.OpenStudio = true
			return m, tea.Quit
		}
		if !isFiltering && key == "esc" {
			return m, tea.Quit
		}
	}

	if m.form != nil {
		prevLoc := m.localeVal
		mdl, cmd := m.form.Update(msg)
		if f, ok := mdl.(*huh.Form); ok {
			m.form = f
		}
		rebuiltCmd := m.syncStepAndLiveLocale(prevLoc)
		if rebuiltCmd != nil {
			cmd = tea.Batch(cmd, rebuiltCmd)
		}

		if m.form.State == huh.StateAborted {
			return m, tea.Quit
		}
		if m.form.State == huh.StateCompleted {
			submitCmd := m.handleStep5Submit()
			return m, submitCmd
		}
		return m, cmd
	}
	return m, nil
}

func (m *WizardModel) syncStepAndLiveLocale(prevLoc string) tea.Cmd {
	if m.form == nil {
		return nil
	}
	if focused := m.form.GetFocusedField(); focused != nil {
		switch focused.GetKey() {
		case "locale", "hudLocale":
			m.stepIdx = 0
			if sel, ok := focused.(*huh.Select[string]); ok && focused.GetKey() == "locale" {
				if hovered, ok := sel.Hovered(); ok && hovered != "" {
					m.localeVal = hovered
				}
			}
		case "preset":
			m.stepIdx = 1
		case "valueFormat", "barStyle":
			m.stepIdx = 2
		case "icons", "costEnabled", "currency":
			m.stepIdx = 3
		case "hosts":
			m.stepIdx = 4
		}
	}
	if m.localeVal != prevLoc {
		// Rebuild embedded form synchronously with updated locale strings while remaining on Step 1.
		m.buildHuhForm()
		return m.formInit
	}
	return nil
}

func (m *WizardModel) foreignSelectedHosts() []string {
	foreignMap := make(map[string]bool, len(m.hostChecks))
	for _, hc := range m.hostChecks {
		if hc.ForeignOwner {
			foreignMap[hc.Host] = true
		}
	}
	var out []string
	for _, h := range m.selectedHosts {
		if foreignMap[h] {
			out = append(out, h)
		}
	}
	return out
}

func (m *WizardModel) handleStep5Submit() tea.Cmd {
	foreign := m.foreignSelectedHosts()
	if len(foreign) > 0 {
		m.pendingForeign = foreign
		m.foreignConfirmOpen = true
		return nil
	}
	if err := m.finalizeAndSave(false); err != nil {
		return nil
	}
	return tea.Quit
}

func (m *WizardModel) finalizeAndSave(allowForeignReplace bool) error {
	m.errMsg = ""
	m.saveErr = nil

	// Acquire L1a (LOCK_SH) when BinaryInstaller is provided, then install stable binary & managed PATH
	// (even when zero hosts are selected) before saving global config and wiring hosts.
	if m.deps.Binary != nil {
		unlockData, lockErr := m.deps.Binary.AcquireDataSharedLock(m.opts.Env)
		if lockErr != nil {
			m.errMsg = lockErr.Error()
			m.saveErr = lockErr
			return lockErr
		}
		defer unlockData()

		binRes, bErr := m.deps.Binary.InstallToStable(context.Background(), m.deps.Version, m.opts.Env)
		m.result.BinaryResult = &binRes
		if bErr != nil {
			m.errMsg = bErr.Error()
			m.saveErr = bErr
			return bErr
		}
		if binRes.Action != "skipped" && m.deps.Path != nil {
			pRep, _ := m.deps.Path.InstallPath(context.Background(), m.opts.Env, port.PathInstallOptions{
				NoModifyPath: m.opts.NoModifyPath,
			})
			m.result.PathResult = &pRep
			m.result.BinaryResult.PathResult = &pRep
			m.result.BinaryResult.BinaryStatus = m.deps.Binary.InspectBinary(m.deps.Version, m.opts.Env)
			if pRep.Reason == "opt_out" {
				m.result.BinaryResult.PathConfigStatus = "opt_out"
			} else if pRep.OK && pRep.PathGuidance != "" && m.result.BinaryResult.PathGuidance == "" {
				m.result.BinaryResult.PathGuidance = pRep.PathGuidance
			}
		}
	}

	draft := m.buildDraftProfile()
	if m.deps.Config != nil {
		ed, err := m.deps.Config.LoadEditable(m.opts.CWD, false)
		if err != nil {
			m.errMsg = err.Error()
			m.saveErr = err
			return err
		}
		// Merge wizard selections onto any existing global profile without clobbering unrelated fields.
		merged := config.CloneProfile(ed.Profile)
		merged.Schema = wizardSchemaURL
		merged.Preset = draft.Preset
		merged.Locale = draft.Locale
		merged.HUDLocale = draft.HUDLocale
		merged.Metrics.Default.ValueFormat = draft.Metrics.Default.ValueFormat
		merged.Metrics.Default.BarStyle = draft.Metrics.Default.BarStyle
		merged.Theme.Icons = draft.Theme.Icons
		if draft.Cost.Enabled != nil {
			v := *draft.Cost.Enabled
			merged.Cost.Enabled = &v
		}
		merged.Cost.Currency = draft.Cost.Currency

		if _, err := m.deps.Config.SaveDraft(m.opts.CWD, false, ed.Profile, merged, ed.RawSHA256, false); err != nil {
			m.errMsg = err.Error()
			m.saveErr = err
			return err
		}
		m.result.Saved = true
	}

	if m.deps.Wire != nil && len(m.selectedHosts) > 0 {
		foreignSet := make(map[string]bool, len(m.hostChecks))
		for _, hc := range m.hostChecks {
			if hc.ForeignOwner {
				foreignSet[hc.Host] = true
			}
		}
		var wireErrs []string
		for _, h := range m.selectedHosts {
			isForeign := foreignSet[h]
			if isForeign && !allowForeignReplace {
				continue
			}
			if _, err := m.deps.Wire.WireWithOptions(context.Background(), h, port.WireOptions{
				Replace: isForeign && allowForeignReplace,
				CWD:     m.opts.CWD,
			}); err != nil {
				wireErrs = append(wireErrs, fmt.Sprintf("%s: %v", h, err))
			} else {
				m.result.WiredHosts = append(m.result.WiredHosts, h)
			}
		}
		if len(wireErrs) > 0 {
			err := errors.New(strings.Join(wireErrs, "; "))
			m.errMsg = err.Error()
			m.saveErr = err
			return err
		}
	}
	return nil
}

func (m *WizardModel) backupHintForHosts(hosts []string) string {
	dir := strings.TrimSpace(m.opts.BackupDir)
	if dir == "" {
		dir = "~/.local/share/agent-hud/backups"
	}
	var paths []string
	for _, h := range hosts {
		name := strings.ToLower(h) + "-statusline.json"
		if strings.EqualFold(h, "pi") {
			name = "pi-wire.json"
		}
		paths = append(paths, filepath.Join(dir, name))
	}
	return strings.Join(paths, ", ")
}

// View renders the 5-step progress strip, live HUD preview, embedded Huh v2 form, and foreign
// confirm modal strictly bounded to the physical terminal viewport (exact H lines, footer at H-1, width <= W).
func (m *WizardModel) View() tea.View {
	tr := m.deps.Translator
	loc := m.resolvedLocale()
	w := m.width
	if w <= 0 {
		w = 120
	}
	h := m.height
	if h <= 0 {
		h = 36
	}

	footer := renderSingleLineBar(
		m.styles.Footer,
		tText(tr, loc, "wizard.footer", "[↑/↓] Select  [Space] Toggle  [Enter] Next  [g] Config Studio  [Esc] Cancel"),
		w,
	)
	if h == 1 {
		v := tea.NewView(footer)
		v.AltScreen = true
		return v
	}

	header := renderSingleLineBar(
		m.styles.HeaderBar,
		m.styles.Title.Render(tText(tr, loc, "wizard.title", "agent-hud Setup Wizard"))+
			"  "+m.styles.BadgeAccent.Render(fmt.Sprintf("%d/5", m.stepIdx+1))+
			"  "+m.styles.Muted.Render(tText(tr, loc, "wizard.skip_to_studio", "[g] Config Studio")),
		w,
	)

	var bottomChrome []string
	if m.errMsg != "" {
		bottomChrome = append(bottomChrome, m.styles.ToastErr.Render(clipLineVisible(" "+m.errMsg, w)))
	}
	bottomH := 1 + len(bottomChrome)

	// 5-step progress indicator (degrades to single active step badge on <24 cols or tight height).
	stepKeys := []string{"wizard.step.1", "wizard.step.2", "wizard.step.3", "wizard.step.4", "wizard.step.5"}
	activeStepIdx := m.stepIdx
	if activeStepIdx < 0 || activeStepIdx >= len(stepKeys) {
		activeStepIdx = 0
	}
	activeStepLbl := tText(tr, loc, stepKeys[activeStepIdx], fmt.Sprintf("Step %d", activeStepIdx+1)) //nolint:gosec // G602: activeStepIdx is clamped to [0, len(stepKeys)) above
	var stepper string
	if w < 24 {
		stepper = clipLineVisible(m.styles.ChipActive.Render(truncateVisible(activeStepLbl, maxInt(1, w-2))), w)
	} else {
		var stepPills []string
		for i, k := range stepKeys {
			lbl := tText(tr, loc, k, fmt.Sprintf("Step %d", i+1))
			switch {
			case i < m.stepIdx:
				stepPills = append(stepPills, m.styles.BadgeSaved.Render("✓ "+lbl))
			case i == m.stepIdx:
				stepPills = append(stepPills, m.styles.ChipActive.Render(lbl))
			default:
				stepPills = append(stepPills, m.styles.Chip.Render(lbl))
			}
		}
		stepper = wrapChips(stepPills, w)
		if h < 18 && blockLines(stepper) > 1 {
			stepper = clipLineVisible(m.styles.ChipActive.Render(truncateVisible(activeStepLbl, maxInt(1, w-2))), w)
		}
	}

	topBlocks := []string{header}
	if stepper != "" && h >= 4 {
		topBlocks = append(topBlocks, stepper)
	}
	topH := 0
	for _, blk := range topBlocks {
		topH += blockLines(blk)
	}
	remaining := h - topH - bottomH
	if remaining < 0 {
		remaining = 0
	}

	var body string
	if m.foreignConfirmOpen {
		title := "⚠ " + tText(tr, loc, "wizard.foreign_confirm.title", "Confirm Replacing Third-Party Status Line")
		bodyLines := []string{
			fmt.Sprintf("%s: %s", tText(tr, loc, "wizard.foreign_confirm.hosts", "Affected Hosts"), strings.Join(m.pendingForeign, ", ")),
			fmt.Sprintf("%s: %s", tText(tr, loc, "wizard.foreign_confirm.backup_hint", "Backup Path"), m.backupHintForHosts(m.pendingForeign)),
			tText(tr, loc, "wizard.foreign_confirm.body", "Selected host(s) already have a third-party statusLine/status_line_provider."),
		}
		actions := []string{
			m.styles.Warn.Render(tText(tr, loc, "wizard.foreign_confirm.accept", "[Y] Backup & Replace")),
			m.styles.ChipActive.Render(tText(tr, loc, "wizard.foreign_confirm.decline", "[N] Keep Untouched")),
			m.styles.Chip.Render(tText(tr, loc, "wizard.foreign_confirm.back", "[Esc] Back to Step 5")),
		}

		availModalH := remaining
		if remaining >= 18 && w >= 24 {
			prevBudget := minInt(remaining-11, 14)
			if previewStr := m.preview.Render(
				context.Background(),
				m.deps.Preview,
				tr,
				m.styles,
				loc,
				m.buildDraftProfile(),
				m.opts.Env,
				w,
				h,
				prevBudget,
				true,
			); previewStr != "" {
				pLines := blockLines(previewStr)
				if remaining-pLines >= 10 {
					topBlocks = append(topBlocks, previewStr)
					availModalH = remaining - pLines
				}
			}
		}

		modalBox := renderBoundedModalBox(m.styles, title, bodyLines, actions, 76, w, availModalH)
		if availModalH > 0 && modalBox != "" {
			body = lipgloss.Place(w, availModalH, lipgloss.Center, lipgloss.Center, modalBox)
		}
	} else {
		minFormH := 10
		if remaining < 16 {
			minFormH = maxInt(3, remaining/2)
		}
		previewBudget := remaining - minFormH
		if previewBudget > 18 {
			previewBudget = 18
		}
		if previewBudget < 0 {
			previewBudget = 0
		}

		previewStr := ""
		if previewBudget > 0 {
			previewStr = m.preview.Render(
				context.Background(),
				m.deps.Preview,
				tr,
				m.styles,
				loc,
				m.buildDraftProfile(),
				m.opts.Env,
				w,
				h,
				previewBudget,
				true,
			)
		}
		if previewStr != "" {
			topBlocks = append(topBlocks, previewStr)
		}
		bodyH := remaining - blockLines(previewStr)
		if bodyH < 0 {
			bodyH = 0
		}

		if bodyH > 0 {
			formStr := ""
			if m.form != nil {
				formStr = m.form.View()
			}
			if bodyH >= 3 && formStr != "" {
				formStr = "\n" + formStr
			}
			fl := strings.Split(formStr, "\n")
			if len(fl) > bodyH {
				fl = fl[:bodyH]
			}
			for i := range fl {
				fl[i] = clipLineVisible(fl[i], w)
			}
			body = strings.Join(fl, "\n")
		}
	}

	v := tea.NewView(finalizeViewport(topBlocks, body, bottomChrome, footer, w, h))
	v.AltScreen = true
	return v
}

// RunWizard launches the 5-step Huh v2 Setup Wizard in an interactive terminal.
func RunWizard(ctx context.Context, deps Deps, opts WizardOptions, in io.Reader, out io.Writer) (WizardResult, error) {
	model := NewWizardModel(deps, opts)
	progOpts := []tea.ProgramOption{tea.WithContext(ctx)}
	if in != nil {
		progOpts = append(progOpts, tea.WithInput(in))
	}
	if out != nil {
		progOpts = append(progOpts, tea.WithOutput(out))
	}
	p := tea.NewProgram(model, progOpts...)
	finalModel, err := p.Run()
	if err != nil {
		return WizardResult{}, err
	}
	if wm, ok := finalModel.(*WizardModel); ok {
		return wm.Result(), wm.saveErr
	}
	return model.Result(), model.saveErr
}
