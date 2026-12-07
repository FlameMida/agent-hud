package tui

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/maverick/agent-hud/internal/domain/config"
	"github.com/maverick/agent-hud/internal/port"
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

	// Section 2 (Layout & Row Composer) state
	editingNarrowRows bool
	layoutFocus       layoutFocusArea
	selectedRow       int
	selectedChip      int
	paletteIdx        int
	layoutSettingIdx  int
	hideSegCursor     int

	// Section 3 & Section 6 selectors
	metricScopeIdx  int
	hostOverrideIdx int

	// Inline text editing
	editingText bool
	editTarget  string
	editProp    string
	textInput   textinput.Model

	// Top live preview dock
	preview PreviewDock

	// Modals & status feedback
	activeModal string // "", "conflict", "quit", "help"
	toast       string
	toastIsErr  bool
	openWizard  bool
}

// NewStudioModel loads the target single-scope editable config and initializes StudioModel.
func NewStudioModel(deps Deps, opts StudioOptions) (*StudioModel, error) {
	reduced := opts.ReducedMotion || IsReducedMotion(opts.Env)
	m := &StudioModel{
		deps:          deps,
		opts:          opts,
		styles:        NewThemeStyles(opts.Env),
		reducedMotion: reduced,
		width:         120,
		height:        38,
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
		m.toast = ""
		return m, nil
	}

	// 4. Section-specific navigation & mutations.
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
			}
		case "esc", "c":
			m.activeModal = ""
		}
	case "quit":
		switch strings.ToLower(key) {
		case "s":
			if m.saveDraft(false) {
				m.activeModal = ""
				return m, tea.Quit
			}
			// If SaveDraft triggered conflict, activeModal is now "conflict".
		case "d":
			m.activeModal = ""
			return m, tea.Quit
		case "esc", "c":
			m.activeModal = ""
		}
	case "help":
		if key == "esc" || key == "?" || key == "enter" || key == "q" {
			m.activeModal = ""
		}
	}
	return m, nil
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
	// Validate merged effective thresholds so setting only one side never violates warn <= critical.
	effTh := m.draft.EffectiveThresholds()
	if effTh.Context.Warn > effTh.Context.Critical ||
		effTh.Quota.Warn > effTh.Quota.Critical ||
		effTh.Memory.Warn > effTh.Memory.Critical {
		m.setToast("thresholds warn must be <= critical", true)
		return false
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

// View renders the full-screen Option A Config Studio view (AltScreen=true).
func (m *StudioModel) View() tea.View {
	tr := m.deps.Translator
	loc := m.locale
	w := m.width
	if w <= 0 {
		w = 120
	}

	// 1. Header bar: Title + Scope Pill + Dirty/Saved Pill
	scopePill := m.styles.BadgeGlobal.Render(tText(tr, loc, "tui.scope.global", "Global Config"))
	if m.opts.Project {
		scopePill = m.styles.BadgeProject.Render(tText(tr, loc, "tui.scope.project", "Workspace Config (--project)"))
	}
	statusPill := m.styles.BadgeSaved.Render("✓ " + tText(tr, loc, "tui.saved", "SAVED"))
	if m.dirty {
		statusPill = m.styles.BadgeDirty.Render("● " + tText(tr, loc, "tui.dirty", "UNSAVED"))
	}
	header := m.styles.HeaderBar.Width(w).Render(
		m.styles.Title.Render(tText(tr, loc, "tui.title", "agent-hud Config Studio")) + "  " + scopePill + "  " + statusPill,
	)

	// 2. Top Full-Width Live Preview Dock (Option A)
	previewStr := m.preview.Render(
		context.Background(),
		m.deps.Preview,
		tr,
		m.styles,
		loc,
		m.previewProfile(),
		w,
		m.height,
		false,
	)

	// 3. Bottom Workspace: Left 7-Section Nav Rail (or compact strip on <90 cols) + Right Editor Pane
	secKeys := []string{"tui.sec.1", "tui.sec.2", "tui.sec.3", "tui.sec.4", "tui.sec.5", "tui.sec.6", "tui.sec.7"}
	secDescKeys := []string{"tui.sec.1.desc", "tui.sec.2.desc", "tui.sec.3.desc", "tui.sec.4.desc", "tui.sec.5.desc", "tui.sec.6.desc", "tui.sec.7.desc"}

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
		editorBody := m.renderActiveSection(secKeys[m.activeSection], secDescKeys[m.activeSection], w-2)
		workspace = wrapChips(navPills, w-2) + "\n\n" + editorBody
	} else {
		const navW = 24
		var navLines []string
		for i, k := range secKeys {
			lbl := tText(tr, loc, k, fmt.Sprintf("%d", i+1))
			if i == 6 && m.opts.Project {
				lbl += " 🔒"
			}
			lbl = padRightVisible(truncateVisible(lbl, navW-3), navW-3)
			if i == m.activeSection {
				navLines = append(navLines, m.styles.NavActive.Render(lbl))
			} else {
				navLines = append(navLines, m.styles.NavItem.Render(lbl))
			}
		}
		navCol := m.styles.NavRail.Width(navW).Render(strings.Join(navLines, "\n"))
		editorW := w - navW - 2
		if editorW < 40 {
			editorW = 40
		}
		editorCol := lipgloss.NewStyle().Width(editorW).PaddingLeft(1).Render(
			m.renderActiveSection(secKeys[m.activeSection], secDescKeys[m.activeSection], editorW-2),
		)
		workspace = lipgloss.JoinHorizontal(lipgloss.Top, navCol, editorCol)
	}

	// 4. Inline text edit bar or status toast + footer
	parts := []string{header, previewStr, workspace}
	if m.editingText {
		editBar := m.styles.ActionBar.Width(w - 2).Render(
			fmt.Sprintf("Edit %s: %s  [Enter] Apply  [Esc] Cancel", m.editProp, m.textInput.View()),
		)
		parts = append(parts, editBar)
	}
	if m.toast != "" {
		if m.toastIsErr {
			parts = append(parts, m.styles.ToastErr.Render(" "+m.toast))
		} else {
			parts = append(parts, m.styles.ToastOK.Render(" "+m.toast))
		}
	}
	if m.activeModal != "" {
		parts = append(parts, "", renderModalOverlay(tr, m.styles, loc, m.activeModal, w))
	}
	parts = append(parts, m.styles.Footer.Width(w).Render(
		truncateVisible(tText(tr, loc, "tui.footer", "[1-7] Sections  [Ctrl+S] Save  [Ctrl+Z] Undo  [?] Help  [q] Quit"), w-2),
	))

	v := tea.NewView(strings.Join(parts, "\n"))
	v.AltScreen = true
	return v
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
