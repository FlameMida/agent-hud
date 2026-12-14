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
	hostOverrideIdx int // 0="base", 1..4=SupportedHosts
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

// activeEditHost returns "" when editing the base profile layer, or a host ID ("claude"|"agy"|"pi"|"codex")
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

// PreviewState returns a snapshot of the live PreviewDock state (host, format, compact tab).
func (m *StudioModel) PreviewState() PreviewDock {
	return m.preview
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

// View renders the full-screen Option A Config Studio view (AltScreen=true) strictly bounded
// to the physical terminal viewport (exact H physical lines, footer pinned at H-1, width <= W).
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

	// 1. Pinned 1-line Footer (always index H-1).
	footer := renderSingleLineBar(
		m.styles.Footer,
		tText(tr, loc, "tui.footer", "[1-7] Sections  [Ctrl+S] Save  [Ctrl+Z] Undo  [?] Help  [q] Quit"),
		w,
	)
	if h == 1 {
		v := tea.NewView(footer)
		v.AltScreen = true
		return v
	}

	// 2. Single-line Header Bar.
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
	header := renderSingleLineBar(m.styles.HeaderBar, strings.Join(headerParts, "  "), w)

	// 3. Optional bottom chrome above footer (omitted cleanly when empty — zero ghost blank lines).
	var bottomChrome []string
	if m.editingText {
		editText := fmt.Sprintf("%s %s: %s  %s  %s",
			tText(tr, loc, "tui.edit.bar", "Edit"),
			m.editProp,
			m.textInput.View(),
			tText(tr, loc, "tui.edit.apply", "[Enter] Apply"),
			tText(tr, loc, "tui.edit.cancel", "[Esc] Cancel"),
		)
		editW := w
		if editW > m.styles.ActionBar.GetHorizontalFrameSize() {
			bottomChrome = append(bottomChrome, m.styles.ActionBar.Width(editW).Render(clipLineVisible(editText, editW-m.styles.ActionBar.GetHorizontalFrameSize())))
		} else {
			bottomChrome = append(bottomChrome, clipLineVisible(editText, w))
		}
	}
	if m.toast != "" {
		toastLine := clipLineVisible(" "+m.toast, w)
		if m.toastIsErr {
			bottomChrome = append(bottomChrome, m.styles.ToastErr.Render(toastLine))
		} else {
			bottomChrome = append(bottomChrome, m.styles.ToastOK.Render(toastLine))
		}
	}

	bottomH := 1 // pinned footer
	for _, blk := range bottomChrome {
		bottomH += blockLines(blk)
	}
	midH := h - blockLines(header) - bottomH
	if midH < 0 {
		midH = 0
	}

	// 4. Active modal overlay: bounded strictly inside remaining physical viewport.
	if m.activeModal != "" {
		var topBlocks []string
		topBlocks = append(topBlocks, header)
		availModalH := midH
		if midH >= 16 && w >= 24 {
			prevBudget := minInt(midH-10, 14)
			if previewStr := m.preview.Render(
				context.Background(),
				m.deps.Preview,
				tr,
				m.styles,
				loc,
				m.previewProfile(),
				m.opts.Env,
				w,
				h,
				prevBudget,
				false,
			); previewStr != "" {
				pLines := blockLines(previewStr)
				if midH-pLines >= 9 {
					topBlocks = append(topBlocks, previewStr)
					availModalH = midH - pLines
				}
			}
		}
		modalBox := renderModalOverlay(tr, m.styles, loc, m.activeModal, w, availModalH)
		var body string
		if availModalH > 0 && modalBox != "" {
			body = lipgloss.Place(w, availModalH, lipgloss.Center, lipgloss.Center, modalBox)
		}
		v := tea.NewView(finalizeViewport(topBlocks, body, bottomChrome, footer, w, h))
		v.AltScreen = true
		return v
	}

	// 5. Top Live Preview Dock budgeted against remaining physical space.
	secKeys := []string{"tui.sec.1", "tui.sec.2", "tui.sec.3", "tui.sec.4", "tui.sec.5", "tui.sec.6", "tui.sec.7"}
	secDescKeys := []string{"tui.sec.1.desc", "tui.sec.2.desc", "tui.sec.3.desc", "tui.sec.4.desc", "tui.sec.5.desc", "tui.sec.6.desc", "tui.sec.7.desc"}

	var minWorkspaceH int
	switch {
	case w < 24:
		minWorkspaceH = 4 // 1 active section tab + >=3 body lines
	case h < 20:
		minWorkspaceH = maxInt(4, midH/2)
	case h < 32:
		minWorkspaceH = 10
	default:
		minWorkspaceH = 14
	}
	previewBudget := midH - minWorkspaceH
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
			m.previewProfile(),
			m.opts.Env,
			w,
			h,
			previewBudget,
			false,
		)
	}

	topBlocks := []string{header}
	if previewStr != "" {
		topBlocks = append(topBlocks, previewStr)
	}

	bodyH := midH - blockLines(previewStr)
	if bodyH < 0 {
		bodyH = 0
	}

	// 6. Bottom Workspace:
	//    - w < 24: single active section tab + scrollable body
	//    - 24 <= w < 90: compact nav pill strip + scrollable body (degrades to single tab if tight)
	//    - w >= 90: left nav rail + scrollable right editor viewport
	var workspace string
	if bodyH > 0 {
		activeLbl := tText(tr, loc, secKeys[m.activeSection], fmt.Sprintf("%d", m.activeSection+1))
		if m.activeSection == 6 && m.opts.Project {
			activeLbl += " 🔒"
		}

		switch {
		case w < 24:
			navLine := clipLineVisible(m.styles.NavActive.Render(truncateVisible(activeLbl, maxInt(1, w-2))), w)
			vpH := bodyH - 1
			if vpH > 0 {
				rawSec := m.renderActiveSection(secKeys[m.activeSection], secDescKeys[m.activeSection], w)
				workspace = navLine + "\n" + m.renderEditorViewport(rawSec, w, vpH)
			} else {
				workspace = navLine
			}

		case w < 90:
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
			navStrip := wrapChips(navPills, w)
			navH := blockLines(navStrip)
			if navH >= bodyH {
				navStrip = clipLineVisible(m.styles.NavActive.Render(truncateVisible(activeLbl, maxInt(1, w-2))), w)
				navH = 1
			}
			vpH := bodyH - navH
			gapLine := "\n"
			if vpH >= 5 {
				gapLine = "\n\n"
				vpH--
			}
			if vpH > 0 {
				rawSec := m.renderActiveSection(secKeys[m.activeSection], secDescKeys[m.activeSection], w)
				workspace = navStrip + gapLine + m.renderEditorViewport(rawSec, w, vpH)
			} else {
				workspace = navStrip
			}

		default:
			navW := 26
			if w-navW < 20 {
				navW = maxInt(12, w/3)
			}
			innerNavW := maxInt(1, navW-m.styles.NavRail.GetHorizontalFrameSize()-m.styles.NavItem.GetHorizontalFrameSize())
			var navLines []string
			for i, k := range secKeys {
				lbl := tText(tr, loc, k, fmt.Sprintf("%d", i+1))
				if i == 6 && m.opts.Project {
					lbl += " 🔒"
				}
				lbl = padRightVisible(truncateVisible(lbl, innerNavW), innerNavW)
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
			editorW := w - navW
			if editorW < 1 {
				editorW = 1
			}
			vpW := editorW - 1
			if vpW < 1 {
				vpW = 1
			}
			rawSec := m.renderActiveSection(secKeys[m.activeSection], secDescKeys[m.activeSection], vpW)
			vpView := m.renderEditorViewport(rawSec, vpW, bodyH)
			editorCol := lipgloss.NewStyle().Width(editorW).PaddingLeft(1).Render(vpView)
			workspace = lipgloss.JoinHorizontal(lipgloss.Top, navCol, editorCol)
		}
	}

	v := tea.NewView(finalizeViewport(topBlocks, workspace, bottomChrome, footer, w, h))
	v.AltScreen = true
	return v
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func (m *StudioModel) renderEditorViewport(rawSection string, vpW, vpH int) string {
	if vpW <= 0 || vpH <= 0 {
		return ""
	}
	// Pre-clip every content line to vpW so viewport never overflows horizontally.
	rawLines := strings.Split(rawSection, "\n")
	for i, ln := range rawLines {
		rawLines[i] = clipLineVisible(ln, vpW)
	}
	clipped := strings.Join(rawLines, "\n")

	m.editorVP.SetWidth(vpW)
	m.editorVP.SetHeight(vpH)
	m.editorVP.SetContent(clipped)

	if !m.manualScroll {
		focusLine := m.findFocusedLine(clipped)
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
