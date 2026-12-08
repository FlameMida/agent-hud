package tui

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"charm.land/bubbles/v2/textinput"
	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/FlameMida/agent-hud/internal/domain/config"
	"github.com/FlameMida/agent-hud/internal/port"
)

var ansiStripRE = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]|\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)`)

func stripANSISeq(s string) string {
	return ansiStripRE.ReplaceAllString(s, "")
}

// StudioOptions configures the full-screen Bubble Tea v2 Config Studio.
type StudioOptions struct {
	CWD           string
	Project       bool
	Env           map[string]string
	ReducedMotion bool
}

// StudioModel implements Bubble Tea v2 tea.Model for `agent-hud config [--project]`.
type StudioModel struct {
	deps          Deps
	opts          StudioOptions
	styles        ThemeStyles
	reducedMotion bool

	// Configuration state
	editable       port.EditableConfig
	base           config.Profile
	draft          config.Profile
	globalBaseline config.Profile // used only to render accurate --project merged preview
	dirty          bool
	locale         string

	// Layout & viewport
	width         int
	height        int
	activeSection int // 0..6
	fieldIdx      int
	editorVP      viewport.Model
	manualScroll  bool

	// Section 2 (Layout & Row Composer) state
	editingNarrowRows bool
	layoutFocus       layoutFocusArea
	selectedRow       int
	selectedChip      int
	paletteIdx        int
	layoutSettingIdx  int
	hideSegCursor     int

	// Section 3, Section 6 & Section 7 selectors
	metricScopeIdx  int
	hostOverrideIdx int // 0="base", 1..len(SupportedHosts)=SupportedHosts
	customSubField  int // 0=command, 1=label, 2=timeoutMs, 3=cacheTTLMs

	// Inline text editing
	editingText bool
	editTarget  string
	editProp    string
	textInput   textinput.Model

	// Top live preview dock
	preview PreviewDock

	// Modals & status feedback
	activeModal   string // "", "conflict", "quit", "help"
	toast         string
	toastIsErr    bool
	openWizard    bool
	pendingWizard bool
}

// NewStudioModel loads the target single-scope editable config and initializes StudioModel.
func NewStudioModel(deps Deps, opts StudioOptions) (*StudioModel, error) {
	reduced := opts.ReducedMotion || IsReducedMotion(opts.Env)
	vp := viewport.New()
	vp.SetWidth(88)
	vp.SetHeight(20)
	m := &StudioModel{
		deps:          deps,
		opts:          opts,
		styles:        NewThemeStyles(opts.Env),
		reducedMotion: reduced,
		width:         120,
		height:        38,
		editorVP:      vp,
		preview:       NewPreviewDock(reduced),
		textInput:     textinput.New(),
	}
	if err := m.reloadFromDisk(); err != nil {
		return nil, err
	}
	return m, nil
}

func (m *StudioModel) reloadFromDisk() error {
	if m.deps.Config == nil {
		return fmt.Errorf("config use case unavailable")
	}
	ed, err := m.deps.Config.LoadEditable(m.opts.CWD, m.opts.Project)
	if err != nil {
		return err
	}
	m.editable = ed
	m.base = config.CloneProfile(ed.Profile)
	m.draft = config.CloneProfile(ed.Profile)
	if m.opts.Project {
		if gEd, gErr := m.deps.Config.LoadEditable(m.opts.CWD, false); gErr == nil {
			m.globalBaseline = config.CloneProfile(gEd.Profile)
		}
	}
	m.dirty = false
	m.refreshLocale()
	return nil
}

func (m *StudioModel) refreshLocale() {
	cfgLocale := m.draft.Locale
	if cfgLocale == "" && m.opts.Project {
		cfgLocale = m.globalBaseline.Locale
	}
	if m.deps.Translator != nil {
		m.locale = m.deps.Translator.ResolveLocale(cfgLocale, m.opts.Env)
	} else if cfgLocale != "" && cfgLocale != "auto" {
		m.locale = cfgLocale
	} else {
		m.locale = "en"
	}
}

func (m *StudioModel) recomputeDirty() {
	m.dirty = len(config.DiffProfile(m.base, m.draft)) > 0
}

func (m *StudioModel) setToast(msg string, isErr bool) {
	m.toast = msg
	m.toastIsErr = isErr
}

func (m *StudioModel) startTextEdit(target, prop, initial string) {
	m.editingText = true
	m.editTarget = target
	m.editProp = prop
	m.textInput = textinput.New()
	m.textInput.SetValue(initial)
	m.textInput.CursorEnd()
	m.textInput.Focus()
}

func (m *StudioModel) previewProfile() config.Profile {
	if m.opts.Project {
		merged, _ := config.MergeWorkspaceOverlay(m.globalBaseline, m.draft, false)
		return merged
	}
	return m.draft
}

// activeEditHost returns "" when editing the base profile layer, or a supported host ID (see SupportedHosts)
// when editing a hostOverrides.<host> layer.
func (m *StudioModel) activeEditHost() string {
	if m.hostOverrideIdx <= 0 || m.hostOverrideIdx > len(SupportedHosts) {
		return ""
	}
	return SupportedHosts[m.hostOverrideIdx-1]
}

func (m *StudioModel) readEditTarget() config.Profile {
	if h := m.activeEditHost(); h != "" {
		if m.draft.HostOverrides != nil && m.draft.HostOverrides[h] != nil {
			return *m.draft.HostOverrides[h]
		}
		return config.Profile{}
	}
	return m.draft
}

func (m *StudioModel) effectiveEditProfile() config.Profile {
	eff := m.previewProfile()
	if h := m.activeEditHost(); h != "" {
		return eff.WithHostOverride(h)
	}
	return eff
}

func (m *StudioModel) mutateEditTarget(fn func(p *config.Profile)) {
	if h := m.activeEditHost(); h != "" {
		ov := m.ensureHostOverride(h)
		fn(ov)
		m.cleanupHostOverride(h)
		m.preview.SetHost(h)
	} else {
		fn(&m.draft)
	}
	m.recomputeDirty()
}

func (m *StudioModel) cleanupHostOverride(host string) {
	if m.draft.HostOverrides == nil || m.draft.HostOverrides[host] == nil {
		return
	}
	if len(config.DiffProfile(config.Profile{}, *m.draft.HostOverrides[host])) == 0 {
		delete(m.draft.HostOverrides, host)
		if len(m.draft.HostOverrides) == 0 {
			m.draft.HostOverrides = nil
		}
	}
}

func (m *StudioModel) propPath(rel string) string {
	if h := m.activeEditHost(); h != "" {
		return "hostOverrides." + h + "." + rel
	}
	return rel
}

// Draft returns a deep copy of the current in-memory draft Profile.
func (m *StudioModel) Draft() config.Profile {
	return config.CloneProfile(m.draft)
}

// OpenWizardRequested reports whether the user asked to launch the setup wizard from Studio.
func (m *StudioModel) OpenWizardRequested() bool {
	return m.openWizard
}

// ReducedMotion reports whether animations are degraded to static frames.
func (m *StudioModel) ReducedMotion() bool {
	return m.reducedMotion
}

// AnimatorStep returns the current tick frame counter of the live preview animator.
func (m *StudioModel) AnimatorStep() int {
	return m.preview.Animator.Step
}

// ActiveModal returns the active modal identifier ("", "conflict", "quit", or "help").
func (m *StudioModel) ActiveModal() string {
	return m.activeModal
}

// Init schedules gentle animation ticks unless ReducedMotion is active.
func (m *StudioModel) Init() tea.Cmd {
	if m.reducedMotion {
		return nil
	}
	return scheduleAnimTick()
}

// Update handles Bubble Tea v2 messages (keys, window resize, animation ticks).
func (m *StudioModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		if msg.Width > 0 {
			m.width = msg.Width
		}
		if msg.Height > 0 {
			m.height = msg.Height
		}
		return m, nil

	case animTickMsg:
		if m.reducedMotion {
			return m, nil
		}
		m.preview.Animator.Advance()
		return m, scheduleAnimTick()

	case tea.KeyPressMsg:
		return m.handleKeyPress(msg)
	}
	return m, nil
}

func (m *StudioModel) handleKeyPress(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	key := msg.String()

	// 1. Active modal intercepts all keys.
	if m.activeModal != "" {
		return m.handleModalKey(key)
	}

	// 2. Inline text input intercepts all keys until Enter or Esc.
	if m.editingText {
		switch key {
		case "esc":
			m.editingText = false
			return m, nil
		case "enter":
			if err := m.commitTextEdit(m.textInput.Value()); err != nil {
				m.setToast(err.Error(), true)
				return m, nil
			}
			m.editingText = false
			m.setToast("", false)
			return m, nil
		default:
			var cmd tea.Cmd
			m.textInput, cmd = m.textInput.Update(msg)
			return m, cmd
		}
	}

	// 3. Global Studio shortcuts.
	switch key {
	case "ctrl+c":
		return m, tea.Quit
	case "ctrl+s":
		m.saveDraft(false)
		return m, nil
	case "ctrl+z":
		m.undoFromDisk()
		return m, nil
	case "?":
		m.activeModal = "help"
		return m, nil
	case "q", "esc":
		if m.dirty {
			m.activeModal = "quit"
			return m, nil
		}
		return m, tea.Quit
	case "h":
		m.preview.CycleHost()
		return m, nil
	case "f":
		m.preview.ToggleFormat()
		return m, nil
	case "a":
		m.preview.Animator.Toggle()
		return m, nil
	case "t":
		m.preview.CycleCompactTab()
		return m, nil
	case "1", "2", "3", "4", "5", "6", "7":
		m.activeSection = int(key[0] - '1')
		m.fieldIdx = 0
		m.customSubField = 0
		m.manualScroll = false
		m.editorVP.GotoTop()
		m.toast = ""
		return m, nil
	case "pgdown":
		m.editorVP.HalfPageDown()
		m.manualScroll = true
		return m, nil
	case "pgup":
		m.editorVP.HalfPageUp()
		m.manualScroll = true
		return m, nil
	}

	// 4. Section-specific navigation & mutations.
	m.manualScroll = false
	var handled bool
	switch m.activeSection {
	case 0:
		handled = m.handleSection1Key(key)
		if m.openWizard {
			return m, tea.Quit
		}
	case 1:
		handled = m.handleLayoutSectionKey(key)
	case 2:
		handled = m.handleSection3Key(key)
	case 3:
		handled = m.handleSection4Key(key)
	case 4:
		handled = m.handleSection5Key(key)
	case 5:
		handled = m.handleSection6Key(key)
	case 6:
		handled = m.handleSection7Key(key)
	}
	_ = handled
	return m, nil
}

func (m *StudioModel) handleModalKey(key string) (tea.Model, tea.Cmd) {
	switch m.activeModal {
	case "conflict":
		switch strings.ToLower(key) {
		case "r":
			if err := m.reloadFromDisk(); err != nil {
				m.setToast(err.Error(), true)
			} else {
				m.activeModal = ""
				m.setToast(tText(m.deps.Translator, m.locale, "tui.modal.conflict.reload", "Reloaded from disk"), false)
			}
		case "f":
			if m.saveDraft(true) {
				m.activeModal = ""
				if m.pendingWizard {
					m.pendingWizard = false
					m.openWizard = true
					return m, tea.Quit
				}
			}
		case "esc", "c":
			m.activeModal = ""
			m.pendingWizard = false
		}
	case "quit":
		switch strings.ToLower(key) {
		case "s":
			if m.saveDraft(false) {
				m.activeModal = ""
				if m.pendingWizard {
					m.pendingWizard = false
					m.openWizard = true
				}
				return m, tea.Quit
			}
			// If SaveDraft triggered conflict, activeModal is now "conflict".
		case "d":
			m.activeModal = ""
			if m.pendingWizard {
				m.pendingWizard = false
				m.openWizard = true
			}
			return m, tea.Quit
		case "esc", "c":
			m.activeModal = ""
			m.pendingWizard = false
		}
	case "help":
		if key == "esc" || key == "?" || key == "enter" || key == "q" {
			m.activeModal = ""
		}
	}
	return m, nil
}

func checkThresholdPairs(th config.ThresholdsSpec) bool {
	return th.Context.Warn <= th.Context.Critical &&
		th.Quota.Warn <= th.Quota.Critical &&
		th.Memory.Warn <= th.Memory.Critical
}

func (m *StudioModel) saveDraft(force bool) bool {
	if m.deps.Config == nil {
		m.setToast("config use case unavailable", true)
		return false
	}
	if err := config.ValidateProfile(m.draft, m.opts.Project); err != nil {
		m.setToast(err.Error(), true)
		return false
	}
	// Validate merged effective thresholds (including --project global overlay & hostOverrides)
	// so setting only one side never violates warn <= critical.
	eff := m.previewProfile()
	if !checkThresholdPairs(m.draft.EffectiveThresholds()) || !checkThresholdPairs(eff.EffectiveThresholds()) {
		m.setToast("thresholds warn must be <= critical", true)
		return false
	}
	for _, h := range SupportedHosts {
		if eff.HostOverrides != nil && eff.HostOverrides[h] != nil {
			if !checkThresholdPairs(eff.WithHostOverride(h).EffectiveThresholds()) {
				m.setToast(fmt.Sprintf("hostOverrides.%s thresholds warn must be <= critical", h), true)
				return false
			}
		}
	}

	newSHA, err := m.deps.Config.SaveDraft(m.opts.CWD, m.opts.Project, m.base, m.draft, m.editable.RawSHA256, force)
	if err != nil {
		if errors.Is(err, port.ErrConfigConflict) {
			m.activeModal = "conflict"
			return false
		}
		m.setToast(err.Error(), true)
		return false
	}
	m.editable.RawSHA256 = newSHA
	m.editable.Exists = true
	m.base = config.CloneProfile(m.draft)
	m.dirty = false
	m.setToast("✓ "+tText(m.deps.Translator, m.locale, "config.saved", "Configuration updated."), false)
	return true
}

func (m *StudioModel) undoFromDisk() {
	if m.deps.Config == nil {
		return
	}
	if err := m.deps.Config.Undo(m.opts.CWD, m.opts.Project); err != nil {
		m.setToast(err.Error(), true)
		return
	}
	if err := m.reloadFromDisk(); err != nil {
		m.setToast(err.Error(), true)
		return
	}
	m.setToast("↺ "+tText(m.deps.Translator, m.locale, "config.undone", "Configuration restored from undo backup."), false)
}

func blockLines(s string) int {
	if s == "" {
		return 0
	}
	return strings.Count(s, "\n") + 1
}

// View renders the full-screen Option A Config Studio view (AltScreen=true) bounded to terminal height.
func (m *StudioModel) View() tea.View {
	tr := m.deps.Translator
	loc := m.locale
	w := m.width
	if w <= 0 {
		w = 120
	}
	h := m.height
	if h <= 0 {
		h = 38
	}

	// 1. Header bar: Title + Scope Pill + Optional Host Layer Pill + Dirty/Saved Pill
	scopePill := m.styles.BadgeGlobal.Render(tText(tr, loc, "tui.scope.global", "Global Config"))
	if m.opts.Project {
		scopePill = m.styles.BadgeProject.Render(tText(tr, loc, "tui.scope.project", "Workspace Config (--project)"))
	}
	statusPill := m.styles.BadgeSaved.Render("✓ " + tText(tr, loc, "tui.saved", "SAVED"))
	if m.dirty {
		statusPill = m.styles.BadgeDirty.Render("● " + tText(tr, loc, "tui.dirty", "UNSAVED"))
	}
	headerParts := []string{
		m.styles.Title.Render(tText(tr, loc, "tui.title", "agent-hud Config Studio")),
		scopePill,
	}
	if editHost := m.activeEditHost(); editHost != "" {
		headerParts = append(headerParts, m.styles.BadgeAccent.Render(
			tText(tr, loc, "tui.layer.override_badge", "Layer")+": hostOverrides."+editHost,
		))
	}
	headerParts = append(headerParts, statusPill)
	header := m.styles.HeaderBar.Width(w).MaxWidth(w).Render(strings.Join(headerParts, "  "))

	// 2. Top Full-Width Live Preview Dock (Option A)
	previewStr := m.preview.Render(
		context.Background(),
		m.deps.Preview,
		tr,
		m.styles,
		loc,
		m.previewProfile(),
		w,
		h,
		false,
	)

	// 3. Bottom chrome: optional inline edit bar, optional toast, and footer
	var bottomParts []string
	if m.editingText {
		editBar := m.styles.ActionBar.Width(w - 2).Render(
			fmt.Sprintf("%s %s: %s  %s  %s",
				tText(tr, loc, "tui.edit.bar", "Edit"),
				m.editProp,
				m.textInput.View(),
				tText(tr, loc, "tui.edit.apply", "[Enter] Apply"),
				tText(tr, loc, "tui.edit.cancel", "[Esc] Cancel"),
			),
		)
		bottomParts = append(bottomParts, editBar)
	}
	if m.toast != "" {
		toastLine := truncateVisible(" "+m.toast, w-2)
		if m.toastIsErr {
			bottomParts = append(bottomParts, m.styles.ToastErr.Render(toastLine))
		} else {
			bottomParts = append(bottomParts, m.styles.ToastOK.Render(toastLine))
		}
	} else {
		// Always reserve a constant 1-line status/toast slot above the footer so neither the editor nor footer ever jumps.
		bottomParts = append(bottomParts, "")
	}
	footer := m.styles.Footer.Width(w).MaxWidth(w).Render(
		truncateVisible(tText(tr, loc, "tui.footer", "[1-7] Sections  [Ctrl+S] Save  [Ctrl+Z] Undo  [?] Help  [q] Quit"), w-2),
	)
	bottomParts = append(bottomParts, footer)
	bottomBlock := strings.Join(bottomParts, "\n")
	bottomH := blockLines(bottomBlock)

	// 4. Active modal overlay: centered inside remaining AltScreen viewport without ever clipping!
	if m.activeModal != "" {
		modalBox := renderModalOverlay(tr, m.styles, loc, m.activeModal, w)
		modalLines := blockLines(modalBox)
		availWithPreview := h - blockLines(header) - blockLines(previewStr) - bottomH
		var parts []string
		if availWithPreview >= modalLines {
			parts = append(parts, header, previewStr, lipgloss.Place(w, availWithPreview, lipgloss.Center, lipgloss.Center, modalBox), bottomBlock)
		} else {
			availNoPreview := h - blockLines(header) - bottomH
			if availNoPreview < modalLines {
				availNoPreview = modalLines
			}
			parts = append(parts, header, lipgloss.Place(w, availNoPreview, lipgloss.Center, lipgloss.Center, modalBox), bottomBlock)
		}
		v := tea.NewView(strings.Join(parts, "\n"))
		v.AltScreen = true
		return v
	}

	// 5. Bottom Workspace: Left 7-Section Nav Rail (or compact strip on <90 cols) + Scrollable Right Editor Viewport
	secKeys := []string{"tui.sec.1", "tui.sec.2", "tui.sec.3", "tui.sec.4", "tui.sec.5", "tui.sec.6", "tui.sec.7"}
	secDescKeys := []string{"tui.sec.1.desc", "tui.sec.2.desc", "tui.sec.3.desc", "tui.sec.4.desc", "tui.sec.5.desc", "tui.sec.6.desc", "tui.sec.7.desc"}

	bodyH := h - blockLines(header) - blockLines(previewStr) - bottomH
	if bodyH < 4 {
		bodyH = 4
	}

	var workspace string
	if w < 90 {
		var navPills []string
		for i, k := range secKeys {
			lbl := tText(tr, loc, k, fmt.Sprintf("%d", i+1))
			if i == 6 && m.opts.Project {
				lbl += " 🔒"
			}
			if i == m.activeSection {
				navPills = append(navPills, m.styles.NavActive.Render(lbl))
			} else {
				navPills = append(navPills, m.styles.NavItem.Render(lbl))
			}
		}
		navStrip := wrapChips(navPills, w-2)
		navH := blockLines(navStrip)
		gapLine := "\n"
		vpH := bodyH - navH
		if vpH >= 4 {
			gapLine = "\n\n"
			vpH--
		}
		if vpH < 1 {
			vpH = 1
		}
		rawSec := m.renderActiveSection(secKeys[m.activeSection], secDescKeys[m.activeSection], w-2)
		workspace = navStrip + gapLine + m.renderEditorViewport(rawSec, w-2, vpH)
	} else {
		const navW = 26
		var navLines []string
		for i, k := range secKeys {
			lbl := tText(tr, loc, k, fmt.Sprintf("%d", i+1))
			if i == 6 && m.opts.Project {
				lbl += " 🔒"
			}
			lbl = padRightVisible(truncateVisible(lbl, navW-4), navW-4)
			if i == m.activeSection {
				navLines = append(navLines, m.styles.NavActive.Render(lbl))
			} else {
				navLines = append(navLines, m.styles.NavItem.Render(lbl))
			}
		}
		navCol := m.styles.NavRail.Width(navW).Render(strings.Join(navLines, "\n"))
		if nl := strings.Split(navCol, "\n"); len(nl) > bodyH {
			navCol = strings.Join(nl[:bodyH], "\n")
		}
		editorW := w - navW - 2
		if editorW < 40 {
			editorW = 40
		}
		rawSec := m.renderActiveSection(secKeys[m.activeSection], secDescKeys[m.activeSection], editorW-2)
		vpView := m.renderEditorViewport(rawSec, editorW-2, bodyH)
		editorCol := lipgloss.NewStyle().Width(editorW).PaddingLeft(1).Render(vpView)
		workspace = lipgloss.JoinHorizontal(lipgloss.Top, navCol, editorCol)
	}

	parts := []string{header, previewStr, workspace, bottomBlock}
	v := tea.NewView(strings.Join(parts, "\n"))
	v.AltScreen = true
	return v
}

func (m *StudioModel) renderEditorViewport(rawSection string, vpW, vpH int) string {
	if vpW < 24 {
		vpW = 24
	}
	if vpH < 2 {
		vpH = 2
	}
	m.editorVP.SetWidth(vpW)
	m.editorVP.SetHeight(vpH)
	m.editorVP.SetContent(rawSection)

	if !m.manualScroll {
		focusLine := m.findFocusedLine(rawSection)
		yOff := m.editorVP.YOffset()
		if focusLine < yOff {
			m.editorVP.SetYOffset(focusLine)
		} else if focusLine+3 >= yOff+vpH {
			target := focusLine - vpH + 5
			if target < 0 {
				target = 0
			}
			m.editorVP.SetYOffset(target)
		}
	}
	return m.editorVP.View()
}

func (m *StudioModel) findFocusedLine(rawSection string) int {
	lines := strings.Split(stripANSISeq(rawSection), "\n")
	if m.activeSection == 1 {
		switch m.layoutFocus {
		case layoutFocusRows:
			if m.selectedRow <= 0 {
				return 0
			}
			needle := fmt.Sprintf("[%d]", m.selectedRow)
			for i, ln := range lines {
				if strings.Contains(ln, needle) && strings.Contains(ln, "rows") {
					return i
				}
			}
			return 0
		case layoutFocusPalette:
			needle := tText(m.deps.Translator, m.locale, "tui.layout.palette_title", "Available Module Palette")
			for i, ln := range lines {
				if strings.Contains(ln, needle) {
					return i
				}
			}
		}
	}
	for i, ln := range lines {
		if strings.HasPrefix(ln, "▸ ") || strings.HasPrefix(ln, "  ▸ ") {
			return i
		}
	}
	return 0
}

func (m *StudioModel) renderActiveSection(titleKey, descKey string, editorW int) string {
	tr := m.deps.Translator
	loc := m.locale
	head := m.styles.SecTitle.Render(tText(tr, loc, titleKey, titleKey)) + "\n" +
		m.styles.SecDesc.Render(tText(tr, loc, descKey, "")) + "\n\n"

	var body string
	switch m.activeSection {
	case 0:
		body = m.renderSection1(editorW)
	case 1:
		body = m.renderLayoutSection(editorW)
	case 2:
		body = m.renderSection3(editorW)
	case 3:
		body = m.renderSection4(editorW)
	case 4:
		body = m.renderSection5(editorW)
	case 5:
		body = m.renderSection6(editorW)
	case 6:
		body = m.renderSection7(editorW)
	}
	return head + body
}
