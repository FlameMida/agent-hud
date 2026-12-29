package tui

import (
	"context"
	"fmt"
	"io"
	"strings"
	"time"

	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"

	"github.com/FlameMida/agent-hud/internal/domain/hud"
	"github.com/FlameMida/agent-hud/internal/domain/layout"
	"github.com/FlameMida/agent-hud/internal/port"
)

const inspectPollInterval = 1 * time.Second

type inspectPollTickMsg struct {
	gen uint64
	at  time.Time
}

type inspectLoadedMsg struct {
	gen    uint64
	report port.InspectReport
	err    error
}

func scheduleInspectPoll(gen uint64) tea.Cmd {
	return tea.Tick(inspectPollInterval, func(t time.Time) tea.Msg {
		return inspectPollTickMsg{gen: gen, at: t}
	})
}

// InspectOptions configures the Inspect overflow detail popup.
type InspectOptions struct {
	CWD           string
	Host          string
	SessionID     string
	Locale        string
	Env           map[string]string
	ReducedMotion bool
}

// InspectModel implements a single-key-quit Bubble Tea v2 popup showing unclipped session details,
// multi-session switching, 0-5 section filtering, 1s auto-polling, and empty-snapshot fallback.
type InspectModel struct {
	deps          Deps
	opts          InspectOptions
	styles        ThemeStyles
	reducedMotion bool
	locale        string

	width      int
	height     int
	filter     int // 0=All, 1=Summary, 2=Tools, 3=Tasks, 4=Subagents, 5=Quota/Cost/Env
	sessionIdx int
	autoPoll   bool
	pollGen    uint64
	pollStep   int
	report     port.InspectReport
	vp         viewport.Model
}

// NewInspectModel fetches the initial InspectReport and constructs InspectModel.
func NewInspectModel(deps Deps, opts InspectOptions) *InspectModel {
	reduced := opts.ReducedMotion || IsReducedMotion(opts.Env)
	loc := "en"
	reqLocale := strings.TrimSpace(opts.Locale)
	if reqLocale == "" {
		reqLocale = "auto"
	}
	if deps.Translator != nil {
		loc = deps.Translator.ResolveLocale(reqLocale, opts.Env)
	} else if reqLocale != "auto" {
		loc = reqLocale
	}

	vp := viewport.New()
	vp.SetWidth(116)
	vp.SetHeight(24)

	initGen := uint64(0)
	if !reduced {
		initGen = 1
	}

	m := &InspectModel{
		deps:          deps,
		opts:          opts,
		styles:        NewThemeStyles(opts.Env),
		reducedMotion: reduced,
		locale:        loc,
		width:         120,
		height:        34,
		filter:        0,
		autoPoll:      !reduced,
		pollGen:       initGen,
		vp:            vp,
	}
	m.refresh(opts.Host, opts.SessionID)
	return m
}

func (m *InspectModel) applyReport(rep port.InspectReport) {
	m.report = rep
	if loc := strings.TrimSpace(rep.EffectiveLocale); loc != "" {
		m.locale = loc
	}
	for i, s := range rep.Sessions {
		if s.HostID == rep.HostID && s.SessionID == rep.SessionID {
			m.sessionIdx = i
			break
		}
	}
	m.syncViewportContent()
}

func (m *InspectModel) refresh(host, sessionID string) {
	if m.deps.Inspect == nil {
		return
	}
	rep, err := m.deps.Inspect.Inspect(context.Background(), port.InspectRequest{
		HostID:    host,
		SessionID: sessionID,
		CWD:       m.opts.CWD,
		Env:       m.opts.Env,
	})
	if err != nil {
		return
	}
	m.applyReport(rep)
}

func (m *InspectModel) fetchInspectCmd(gen uint64, host, sessionID string) tea.Cmd {
	svc := m.deps.Inspect
	cwd := m.opts.CWD
	env := m.opts.Env
	if svc == nil {
		return nil
	}
	return func() tea.Msg {
		rep, err := svc.Inspect(context.Background(), port.InspectRequest{
			HostID:    host,
			SessionID: sessionID,
			CWD:       cwd,
			Env:       env,
		})
		return inspectLoadedMsg{gen: gen, report: rep, err: err}
	}
}

func (m *InspectModel) syncViewportContent() {
	bodyW := m.width - 4
	if bodyW < 40 {
		bodyW = 40
	}
	vpH := m.height - 9
	if vpH < 8 {
		vpH = 8
	}
	m.vp.SetWidth(bodyW)
	m.vp.SetHeight(vpH)
	m.vp.SetContent(m.renderSections(bodyW))
}

// ActiveFilter returns the active section filter index (0..5).
func (m *InspectModel) ActiveFilter() int { return m.filter }

// AutoPolling reports whether 1s auto-refresh polling is currently active.
func (m *InspectModel) AutoPolling() bool { return m.autoPoll }

// ActiveHost returns the active inspected session's host ID.
func (m *InspectModel) ActiveHost() string { return m.report.HostID }

// ActiveSessionID returns the active inspected session's ID.
func (m *InspectModel) ActiveSessionID() string { return m.report.SessionID }

// PollGen returns the current poll generation counter used to drop stale timers.
func (m *InspectModel) PollGen() uint64 { return m.pollGen }

// Init schedules the 1s auto-polling tick when enabled.
func (m *InspectModel) Init() tea.Cmd {
	if m.autoPoll && !m.reducedMotion {
		return scheduleInspectPoll(m.pollGen)
	}
	return nil
}

// Update handles single-key quit, 0-5 filtering, left/right session switch, j/k scrolling, p polling, and r refresh.
func (m *InspectModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		if msg.Width > 0 {
			m.width = msg.Width
		}
		if msg.Height > 0 {
			m.height = msg.Height
		}
		m.syncViewportContent()
		return m, nil

	case inspectPollTickMsg:
		if !m.autoPoll || m.reducedMotion || msg.gen != m.pollGen {
			return m, nil
		}
		m.pollStep++
		return m, tea.Batch(
			m.fetchInspectCmd(msg.gen, m.report.HostID, m.report.SessionID),
			scheduleInspectPoll(m.pollGen),
		)

	case inspectLoadedMsg:
		if msg.err == nil && (msg.gen == 0 || msg.gen == m.pollGen) {
			m.applyReport(msg.report)
		}
		return m, nil

	case tea.KeyPressMsg:
		key := msg.String()
		switch key {
		case "q", "esc", "enter", "ctrl+c":
			return m, tea.Quit
		case "0", "1", "2", "3", "4", "5":
			m.filter = int(key[0] - '0')
			m.vp.GotoTop()
			m.syncViewportContent()
			return m, nil
		case "left":
			if len(m.report.Sessions) > 1 {
				m.sessionIdx = (m.sessionIdx - 1 + len(m.report.Sessions)) % len(m.report.Sessions)
				sel := m.report.Sessions[m.sessionIdx]
				m.refresh(sel.HostID, sel.SessionID)
			}
			return m, nil
		case "right":
			if len(m.report.Sessions) > 1 {
				m.sessionIdx = (m.sessionIdx + 1) % len(m.report.Sessions)
				sel := m.report.Sessions[m.sessionIdx]
				m.refresh(sel.HostID, sel.SessionID)
			}
			return m, nil
		case "p":
			if !m.reducedMotion {
				m.pollGen++
				m.autoPoll = !m.autoPoll
				if m.autoPoll {
					return m, scheduleInspectPoll(m.pollGen)
				}
			}
			return m, nil
		case "r":
			m.refresh(m.report.HostID, m.report.SessionID)
			return m, nil
		case "j", "down":
			m.vp.ScrollDown(1)
			return m, nil
		case "k", "up":
			m.vp.ScrollUp(1)
			return m, nil
		case "pgdown":
			m.vp.HalfPageDown()
			return m, nil
		case "pgup":
			m.vp.HalfPageUp()
			return m, nil
		}
	}
	return m, nil
}

// View renders the inspect popup header, session switcher, 0-5 filter bar, scrollable cards, and footer.
func (m *InspectModel) View() tea.View {
	tr := m.deps.Translator
	loc := m.locale
	w := m.width
	if w <= 0 {
		w = 120
	}
	h := m.height
	if h <= 0 {
		h = 34
	}

	pollBadge := m.styles.ChipLocked.Render(tText(tr, loc, "inspect.polling.off", "Auto-Refresh 1s: PAUSED"))
	if m.autoPoll && !m.reducedMotion {
		spin := spinnerFrames[m.pollStep%len(spinnerFrames)]
		pollBadge = m.styles.BadgeAccent.Render(spin + " " + tText(tr, loc, "inspect.polling.on", "Auto-Refresh 1s: ON"))
	}
	ageText := fmt.Sprintf("%s: %ds", tText(tr, loc, "inspect.age", "Snapshot Age"), m.report.AgeSec)
	if m.report.FallbackEmpty {
		ageText = tText(tr, loc, "inspect.empty.title", "No Rendered Session Snapshot Yet")
	}

	header := m.styles.HeaderBar.Width(w).MaxWidth(w).Render(
		m.styles.Title.Render(tText(tr, loc, "inspect.title", "agent-hud Session Inspector")) +
			"  " + pollBadge + "  " + m.styles.Muted.Render(ageText),
	)

	// Recent sessions bar
	var sessPills []string
	for i, s := range m.report.Sessions {
		lbl := fmt.Sprintf("%s:%s (%ds)", s.HostID, truncateVisible(s.SessionID, 12), s.AgeSec)
		if i == m.sessionIdx && !m.report.FallbackEmpty {
			sessPills = append(sessPills, m.styles.ChipActive.Render(lbl))
		} else {
			sessPills = append(sessPills, m.styles.Chip.Render(lbl))
		}
	}
	sessBar := m.styles.Muted.Render(tText(tr, loc, "inspect.fallback_bar", "(live local workspace fallback)"))
	if len(sessPills) > 0 {
		sessBar = wrapChips(sessPills, w-2)
	}

	// 0-5 filter strip
	filterKeys := []string{
		"inspect.filter.0", "inspect.filter.1", "inspect.filter.2",
		"inspect.filter.3", "inspect.filter.4", "inspect.filter.5",
	}
	var filterPills []string
	for i, fk := range filterKeys {
		lbl := tText(tr, loc, fk, fmt.Sprintf("[%d]", i))
		if i == m.filter {
			filterPills = append(filterPills, m.styles.ChipActive.Render(lbl))
		} else {
			filterPills = append(filterPills, m.styles.Chip.Render(lbl))
		}
	}
	filterBar := wrapChips(filterPills, w-2)

	footer := m.styles.Footer.Width(w).MaxWidth(w).Render(
		truncateVisible(tText(tr, loc, "inspect.footer", "[0-5] Filter  [←/→] Session  [j/k] Scroll  [p] Poll  [r] Refresh  [q/Esc/Enter] Close"), w-2),
	)

	bodyW := w - 4
	if bodyW < 40 {
		bodyW = 40
	}
	vpH := h - blockLines(header) - blockLines(sessBar) - blockLines(filterBar) - blockLines(footer)
	if vpH < 4 {
		vpH = 4
	}
	if m.vp.Width() != bodyW {
		m.vp.SetWidth(bodyW)
		m.vp.SetContent(m.renderSections(bodyW))
	}
	if m.vp.Height() != vpH {
		m.vp.SetHeight(vpH)
	}

	viewStr := strings.Join([]string{
		header,
		sessBar,
		filterBar,
		m.vp.View(),
		footer,
	}, "\n")

	v := tea.NewView(viewStr)
	v.AltScreen = true
	return v
}

func (m *InspectModel) renderSections(cardW int) string {
	tr := m.deps.Translator
	loc := m.locale
	rep := m.report
	st := rep.State
	boxW := cardW - 2
	if boxW < 34 {
		boxW = 34
	}

	var cards []string

	if rep.FallbackEmpty {
		banner := m.styles.Warn.Render("ⓘ "+tText(tr, loc, "inspect.empty.title", "No Rendered Session Snapshot Yet")) +
			"\n" + tText(tr, loc, "inspect.empty.desc", "Showing live local workspace probe and cached cost/quota snapshots.")
		cards = append(cards, m.styles.LockBanner.Width(boxW).Render(banner))
	}

	// 1. Summary & Model (skip empty session cards in FallbackEmpty mode when filter == 0)
	if (!rep.FallbackEmpty && m.filter == 0) || m.filter == 1 {
		model := layout.RedactText(st.Model.DisplayName)
		if model == "" {
			model = layout.RedactText(st.Model.ID)
		}
		if model == "" {
			model = "-"
		}
		var rows []string
		rows = append(rows, m.styles.Accent.Render(tText(tr, loc, "inspect.sec.summary", "Session Summary & Model")))
		rows = append(rows, fmt.Sprintf("%s: %s  |  %s: %s  |  %s: %s",
			tText(tr, loc, "inspect.label.host", "Host"), nonEmptyOr(layout.RedactText(rep.HostID), "-"),
			tText(tr, loc, "inspect.label.session", "Session"), nonEmptyOr(layout.RedactText(rep.SessionID), "-"),
			tText(tr, loc, "inspect.label.model", "Model"), model,
		))
		rows = append(rows, fmt.Sprintf("%s: %s  |  %s: %s",
			tText(tr, loc, "inspect.label.context", "Context"), formatInspectContext(st.Context, true),
			tText(tr, loc, "inspect.label.status", "Status"), nonEmptyOr(layout.RedactText(st.Status.State), "-"),
		))
		if st.ContextDiagnostics != nil {
			rows = append(rows, formatContextDiagnosticsLines(st.ContextDiagnostics, st.Session, tr, loc)...)
		}
		if st.Tokens != nil {
			rows = append(rows, fmt.Sprintf("%s: %s",
				tText(tr, loc, "inspect.label.tokens", "Tokens"), formatInspectTokensLine(st.Tokens),
			))
		}
		if st.Speed != nil {
			rows = append(rows, fmt.Sprintf("%s: %s",
				tText(tr, loc, "inspect.label.speed", "Speed"), formatSpeedSummary(st.Speed),
			))
		}
		cards = append(cards, m.styles.RowCard.Width(boxW).Render(strings.Join(rows, "\n")))
	}

	// 2. Tools
	if (!rep.FallbackEmpty && m.filter == 0) || m.filter == 2 {
		var rows []string
		rows = append(rows, m.styles.Accent.Render(tText(tr, loc, "inspect.sec.tools", "Tools")))
		if len(st.Tools) == 0 {
			rows = append(rows, m.styles.Muted.Render("  "+tText(tr, loc, "inspect.no_tools", "(no tool activity recorded)")))
		} else {
			for _, tc := range st.Tools {
				stateTag := m.styles.OK.Render("✓")
				if tc.Running {
					stateTag = m.styles.Accent.Render("▸ " + tText(tr, loc, "inspect.label.running", "Running"))
				} else if tc.HasError {
					stateTag = m.styles.Critical.Render("✗ ERR")
				}
				line := fmt.Sprintf("  %s %s", stateTag, layout.RedactSensitive(tc.Name))
				if tc.Target != "" {
					line += "  →  " + layout.RedactSensitive(tc.Target)
				}
				if tc.Count > 0 && !tc.Running {
					line += fmt.Sprintf("  (×%d)", tc.Count)
				}
				rows = append(rows, line)
			}
		}
		cards = append(cards, m.styles.RowCard.Width(boxW).Render(strings.Join(rows, "\n")))
	}

	// 3. Tasks
	if (!rep.FallbackEmpty && m.filter == 0) || m.filter == 3 {
		var rows []string
		rows = append(rows, m.styles.Accent.Render(tText(tr, loc, "inspect.sec.tasks", "Tasks & Todos")))
		if st.Tasks == nil || (st.Tasks.Total == 0 && len(st.Tasks.Items) == 0) {
			rows = append(rows, m.styles.Muted.Render("  "+tText(tr, loc, "inspect.no_tasks", "(no tasks recorded)")))
		} else {
			rows = append(rows, fmt.Sprintf("  %s: %d / %d", tText(tr, loc, "inspect.label.progress", "Progress"), st.Tasks.Done, st.Tasks.Total))
			for _, it := range st.Tasks.Items {
				mark := "[ ]"
				if it.Done {
					mark = m.styles.OK.Render("[✓]")
				}
				rows = append(rows, fmt.Sprintf("  %s %s", mark, layout.RedactSensitive(it.Text)))
			}
		}
		cards = append(cards, m.styles.RowCard.Width(boxW).Render(strings.Join(rows, "\n")))
	}

	// 4. Subagents
	if (!rep.FallbackEmpty && m.filter == 0) || m.filter == 4 {
		var rows []string
		rows = append(rows, m.styles.Accent.Render(tText(tr, loc, "inspect.sec.agents", "Subagents")))
		if st.Agents == nil || (st.Agents.Total == 0 && len(st.Agents.Items) == 0) {
			rows = append(rows, m.styles.Muted.Render("  "+tText(tr, loc, "inspect.no_agents", "(no subagents recorded)")))
		} else {
			rows = append(rows, fmt.Sprintf("  %s: %d / %s: %d",
				tText(tr, loc, "inspect.label.running", "Running"), st.Agents.Running,
				tText(tr, loc, "inspect.label.total", "Total"), st.Agents.Total,
			))
			for _, ag := range st.Agents.Items {
				tag := m.styles.OK.Render(tText(tr, loc, "inspect.label.done", "done"))
				if ag.Running {
					tag = m.styles.Accent.Render(tText(tr, loc, "inspect.label.running", "running"))
				}
				rows = append(rows, fmt.Sprintf("  • %s  [%s]", layout.RedactSensitive(ag.Role), tag))
			}
		}
		cards = append(cards, m.styles.RowCard.Width(boxW).Render(strings.Join(rows, "\n")))
	}

	// 5. Quota, Cost Ledger & Workspace Env/Git/Memory
	if m.filter == 0 || m.filter == 5 {
		resetLbl := tText(tr, loc, "inspect.label.reset", "reset")
		formatBucket := func(b hud.QuotaBucket) string {
			s := fmt.Sprintf("%s %.0f%%", nonEmptyOr(b.Label, b.ID), b.Ratio.UsedPct)
			if strings.TrimSpace(b.ResetText) != "" {
				s += fmt.Sprintf(" (%s %s)", resetLbl, b.ResetText)
			}
			return s
		}

		var qRows []string
		qRows = append(qRows, m.styles.Accent.Render(tText(tr, loc, "inspect.sec.quota", "Quota Snapshots & Spend Ledger")))
		qRows = append(qRows, m.styles.Muted.Render("  "+tText(tr, loc, "inspect.quota.note", "Render hot path uses zero synchronous network; background async catalog/quota refresh is on by default (disable via behavior.offline or AGENT_HUD_OFFLINE).")))
		if !rep.CostEnabled {
			qRows = append(qRows, fmt.Sprintf("  %s: %s",
				tText(tr, loc, "inspect.label.ledger", "Ledger"),
				m.styles.Muted.Render(tText(tr, loc, "inspect.ledger.disabled", "Cost tracking disabled (enable via cost.enabled=true)")),
			))
		} else {
			ledgerLine := fmt.Sprintf("  %s: %s $%.2f  |  %s $%.2f  (%d %s)",
				tText(tr, loc, "inspect.label.ledger", "Ledger"),
				tText(tr, loc, "inspect.label.today", "Today"), rep.Ledger.TodayUSD,
				tText(tr, loc, "inspect.label.week", "7-Day"), rep.Ledger.WeekUSD,
				rep.Ledger.SessionCount, tText(tr, loc, "inspect.label.sessions_unit", "sessions"),
			)
			if st.Cost != nil && st.Cost.HasSession {
				costDisplay := formatSessionCostDisplay(st.Cost)
				ledgerLine = fmt.Sprintf("  %s: %s %s  |  %s $%.2f  |  %s $%.2f  (%d %s)",
					tText(tr, loc, "inspect.label.ledger", "Ledger"),
					tText(tr, loc, "inspect.label.session_cost", "Session"), costDisplay,
					tText(tr, loc, "inspect.label.today", "Today"), rep.Ledger.TodayUSD,
					tText(tr, loc, "inspect.label.week", "7-Day"), rep.Ledger.WeekUSD,
					rep.Ledger.SessionCount, tText(tr, loc, "inspect.label.sessions_unit", "sessions"),
				)
			}
			qRows = append(qRows, ledgerLine)
		}

		staleLbl := tText(tr, loc, "inspect.quota.stale", "STALE")
		if len(rep.Quotas) == 0 && len(st.Quotas) == 0 {
			qRows = append(qRows, m.styles.Muted.Render("  "+tText(tr, loc, "inspect.no_quotas", "(no cached quota snapshots)")))
		}
		for _, qs := range rep.Quotas {
			tag := ""
			if qs.Stale {
				tag = " [" + m.styles.Warn.Render(staleLbl) + "]"
			}
			var parts []string
			for _, b := range qs.Quotas {
				parts = append(parts, formatBucket(b))
			}
			qRows = append(qRows, fmt.Sprintf("  %s%s: %s", maskInspectQuotaScope(qs.ScopeKey), tag, strings.Join(parts, " | ")))
		}
		if len(rep.Quotas) == 0 && len(st.Quotas) > 0 {
			var parts []string
			for _, b := range st.Quotas {
				parts = append(parts, formatBucket(b))
			}
			qRows = append(qRows, fmt.Sprintf("  %s: %s", nonEmptyOr(rep.HostID, "session"), strings.Join(parts, " | ")))
		}
		cards = append(cards, m.styles.RowCard.Width(boxW).Render(strings.Join(qRows, "\n")))

		var eRows []string
		eRows = append(eRows, m.styles.Accent.Render(tText(tr, loc, "inspect.sec.env", "Workspace Environment, Git & Memory")))
		eRows = append(eRows, fmt.Sprintf("  %s: %s", tText(tr, loc, "inspect.label.cwd", "CWD"), layout.RedactText(nonEmptyOr(rep.CWD, st.Workspace.CWD))))
		if st.Git != nil {
			eRows = append(eRows, fmt.Sprintf("  Git: %s  (staged:%d mod:%d ahead:%d +%d/-%d)",
				layout.RedactText(st.Git.Branch), st.Git.Staged, st.Git.Modified, st.Git.Ahead, st.Git.AddedLines, st.Git.DelLines))
		}
		if st.Env != nil {
			eRows = append(eRows, fmt.Sprintf("  %s: sandbox=%v (known=%v)  rules=%d  hooks=%d",
				tText(tr, loc, "inspect.label.env", "Env"), st.Env.SandboxOn, st.Env.SandboxKnown, st.Env.RuleFiles, st.Env.HookCount))
		}
		if st.MCP != nil {
			eRows = append(eRows, fmt.Sprintf("  %s: %s",
				tText(tr, loc, "inspect.label.mcp", "MCP"), formatInspectMCPLine(st.MCP),
			))
		}
		if st.Memory != nil {
			eRows = append(eRows, fmt.Sprintf("  %s: %s",
				tText(tr, loc, "inspect.label.memory", "Memory"), formatMemoryRatio(st.Memory)))
		}
		cards = append(cards, m.styles.RowCard.Width(boxW).Render(strings.Join(eRows, "\n")))
	}

	return strings.Join(cards, "\n")
}

// RunInspect runs the interactive single-key-quit Inspect popup.
func RunInspect(ctx context.Context, deps Deps, opts InspectOptions, in io.Reader, out io.Writer) error {
	model := NewInspectModel(deps, opts)
	progOpts := []tea.ProgramOption{tea.WithContext(ctx)}
	if in != nil {
		progOpts = append(progOpts, tea.WithInput(in))
	}
	if out != nil {
		progOpts = append(progOpts, tea.WithOutput(out))
	}
	p := tea.NewProgram(model, progOpts...)
	_, err := p.Run()
	return err
}

// FormatInspectPlain formats an InspectReport into structured ANSI-free text for non-TTY / --plain output.
func FormatInspectPlain(report port.InspectReport, tr port.Translator, locale string) string {
	if locale == "" {
		locale = "en"
	}
	var b strings.Builder
	b.WriteString(tText(tr, locale, "inspect.title", "agent-hud Session Inspector"))
	b.WriteByte('\n')

	if report.FallbackEmpty {
		b.WriteString("Status: " + tText(tr, locale, "inspect.empty.title", "No Rendered Session Snapshot Yet") + "\n")
		b.WriteString(tText(tr, locale, "inspect.empty.desc", "Showing live local workspace probe and cached cost/quota snapshots.") + "\n")
	} else {
		fmt.Fprintf(&b, "Session: %s:%s (age %ds)\n", layout.RedactText(report.HostID), layout.RedactText(report.SessionID), report.AgeSec)
	}
	if report.CWD != "" {
		fmt.Fprintf(&b, "CWD: %s\n", layout.RedactText(report.CWD))
	}

	st := report.State
	if st.Model.DisplayName != "" || st.Model.ID != "" {
		fmt.Fprintf(&b, "Model: %s\n", layout.RedactText(nonEmptyOr(st.Model.DisplayName, st.Model.ID)))
	}
	if st.Context.HasPct || st.Context.HasLimit || st.Context.UsedUnknown {
		fmt.Fprintf(&b, "Context: %s\n", formatInspectContext(st.Context, false))
	}
	if st.ContextDiagnostics != nil {
		for _, ln := range formatContextDiagnosticsLines(st.ContextDiagnostics, st.Session, tr, locale) {
			b.WriteString(ln)
			b.WriteByte('\n')
		}
	}
	if st.Tokens != nil {
		fmt.Fprintf(&b, "%s: %s\n", tText(tr, locale, "inspect.label.tokens", "Tokens"), formatInspectTokensLine(st.Tokens))
	}
	if st.Speed != nil {
		fmt.Fprintf(&b, "Speed: %s\n", formatSpeedSummary(st.Speed))
	}
	if len(st.Tools) > 0 {
		b.WriteString("\n" + tText(tr, locale, "inspect.sec.tools", "Tools") + ":\n")
		for _, tc := range st.Tools {
			state := "done"
			if tc.Running {
				state = "running"
			}
			fmt.Fprintf(&b, "  - [%s] %s %s\n", state, layout.RedactText(tc.Name), layout.RedactText(tc.Target))
		}
	}
	if st.Tasks != nil && (st.Tasks.Total > 0 || len(st.Tasks.Items) > 0) {
		fmt.Fprintf(&b, "\n%s (%d/%d):\n", tText(tr, locale, "inspect.sec.tasks", "Tasks"), st.Tasks.Done, st.Tasks.Total)
		for _, it := range st.Tasks.Items {
			mark := "[ ]"
			if it.Done {
				mark = "[x]"
			}
			fmt.Fprintf(&b, "  %s %s\n", mark, layout.RedactText(it.Text))
		}
	}
	if st.Agents != nil && (st.Agents.Total > 0 || len(st.Agents.Items) > 0) {
		fmt.Fprintf(&b, "\n%s (%d/%d):\n", tText(tr, locale, "inspect.sec.agents", "Subagents"), st.Agents.Running, st.Agents.Total)
		for _, ag := range st.Agents.Items {
			state := "done"
			if ag.Running {
				state = "running"
			}
			fmt.Fprintf(&b, "  - %s (%s)\n", layout.RedactText(ag.Role), state)
		}
	}

	b.WriteString("\n" + tText(tr, locale, "inspect.sec.quota", "Quota Snapshots & Spend Ledger") + ":\n")
	b.WriteString("  " + tText(tr, locale, "inspect.quota.note", "Render hot path uses zero synchronous network; background async catalog/quota refresh is on by default (disable via behavior.offline or AGENT_HUD_OFFLINE).") + "\n")
	if !report.CostEnabled {
		fmt.Fprintf(&b, "  Ledger: %s\n", tText(tr, locale, "inspect.ledger.disabled", "Cost tracking disabled (enable via cost.enabled=true)"))
	} else if st.Cost != nil && st.Cost.HasSession {
		fmt.Fprintf(&b, "  Ledger: session=%s today=$%.2f week=$%.2f sessions=%d\n", formatSessionCostDisplay(st.Cost), report.Ledger.TodayUSD, report.Ledger.WeekUSD, report.Ledger.SessionCount)
	} else {
		fmt.Fprintf(&b, "  Ledger: today=$%.2f week=$%.2f sessions=%d\n", report.Ledger.TodayUSD, report.Ledger.WeekUSD, report.Ledger.SessionCount)
	}
	for _, qs := range report.Quotas {
		staleTag := ""
		if qs.Stale {
			staleTag = " [" + tText(tr, locale, "inspect.quota.stale", "STALE") + "]"
		}
		var parts []string
		for _, q := range qs.Quotas {
			parts = append(parts, formatQuotaPlain(q))
		}
		fmt.Fprintf(&b, "  Quota %s%s: %s\n", maskInspectQuotaScope(qs.ScopeKey), staleTag, strings.Join(parts, ", "))
	}
	if len(report.Quotas) == 0 && len(st.Quotas) > 0 {
		var parts []string
		for _, q := range st.Quotas {
			parts = append(parts, formatQuotaPlain(q))
		}
		fmt.Fprintf(&b, "  Quota %s: %s\n", layout.RedactText(nonEmptyOr(report.HostID, "session")), strings.Join(parts, ", "))
	}

	if st.Git != nil || st.Env != nil || st.MCP != nil || st.Memory != nil {
		b.WriteString("\n" + tText(tr, locale, "inspect.sec.env", "Workspace Environment, Git & Memory") + ":\n")
		if st.Git != nil {
			fmt.Fprintf(&b, "  Git: %s (staged=%d mod=%d ahead=%d)\n", layout.RedactText(st.Git.Branch), st.Git.Staged, st.Git.Modified, st.Git.Ahead)
		}
		if st.Env != nil {
			fmt.Fprintf(&b, "  Env: sandbox=%v rules=%d hooks=%d\n", st.Env.SandboxOn, st.Env.RuleFiles, st.Env.HookCount)
		}
		if st.MCP != nil {
			fmt.Fprintf(&b, "  %s: %s\n", tText(tr, locale, "inspect.label.mcp", "MCP"), formatInspectMCPLine(st.MCP))
		}
		if st.Memory != nil {
			fmt.Fprintf(&b, "  Memory: %s\n", formatMemoryRatio(st.Memory))
		}
	}

	return b.String()
}

func formatMemoryRatio(m *hud.MetricRatio) string {
	if m == nil {
		return ""
	}
	if strings.EqualFold(strings.TrimSpace(m.Unit), "bytes") {
		const (
			gib = 1 << 30
			mib = 1 << 20
		)
		if m.Limit >= gib || m.Used >= gib {
			return fmt.Sprintf("%.1f%% (%.1f/%.1f GB)", m.UsedPct, float64(m.Used)/gib, float64(m.Limit)/gib)
		}
		if m.Limit >= mib || m.Used >= mib {
			return fmt.Sprintf("%.1f%% (%.0f/%.0f MB)", m.UsedPct, float64(m.Used)/mib, float64(m.Limit)/mib)
		}
	}
	if strings.TrimSpace(m.Unit) != "" {
		return fmt.Sprintf("%.1f%% (%d/%d %s)", m.UsedPct, m.Used, m.Limit, m.Unit)
	}
	return fmt.Sprintf("%.1f%% (%d/%d)", m.UsedPct, m.Used, m.Limit)
}

func formatQuotaPlain(q hud.QuotaBucket) string {
	lbl := nonEmptyOr(q.Label, q.ID)
	if q.ResetText != "" {
		return fmt.Sprintf("%s=%.0f%% (reset %s)", lbl, q.Ratio.UsedPct, q.ResetText)
	}
	return fmt.Sprintf("%s=%.0f%%", lbl, q.Ratio.UsedPct)
}

func nonEmptyOr(a, fallback string) string {
	if strings.TrimSpace(a) != "" {
		return a
	}
	return fallback
}

func formatSpeedSummary(sp *hud.SpeedInfo) string {
	if sp == nil {
		return "-"
	}
	prefix := ""
	if sp.CurrentProvenance == hud.SpeedProvenanceEstimated {
		prefix = "~"
	}
	prov := string(sp.CurrentProvenance)
	if prov == "" {
		prov = string(hud.SpeedProvenanceUnavailable)
	}
	ttftProv := string(sp.TTFTProvenance)
	if ttftProv == "" {
		ttftProv = string(hud.SpeedProvenanceUnavailable)
	}
	var parts []string
	if sp.CurrentTokSec > 0 {
		parts = append(parts, fmt.Sprintf("%s%.1f tok/s (%s)", prefix, sp.CurrentTokSec, prov))
	} else {
		parts = append(parts, fmt.Sprintf("0.0 tok/s (%s)", prov))
	}
	if sp.SessionAvgTokSec > 0 {
		parts = append(parts, fmt.Sprintf("avg=%.1f tok/s", sp.SessionAvgTokSec))
	}
	parts = append(parts, fmt.Sprintf("ttft=%dms (%s)", sp.TTFTMs, ttftProv))
	return strings.Join(parts, " | ")
}

func formatSessionCostDisplay(c *hud.CostInfo) string {
	if c == nil {
		return "$0.00"
	}
	prefix := "$"
	if c.Estimated {
		prefix = "~$"
	}
	out := fmt.Sprintf("%s%.2f", prefix, c.SessionUSD)
	if src := strings.TrimSpace(c.Source); src != "" {
		out += fmt.Sprintf(" [%s]", layout.RedactText(src))
	}
	return out
}

func maskInspectQuotaScope(scopeKey string) string {
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(scopeKey)), "agy-") {
		return "agy (account)"
	}
	return layout.RedactText(scopeKey)
}

func formatInspectContext(ctx hud.MetricRatio, spaced bool) string {
	sep := "/"
	if spaced {
		sep = " / "
	}
	if ctx.UsedUnknown {
		if ctx.HasPct {
			if ctx.HasLimit && ctx.Limit > 0 {
				return fmt.Sprintf("%.0f%% (?%s%d)", ctx.UsedPct, sep, ctx.Limit)
			}
			return fmt.Sprintf("%.0f%%", ctx.UsedPct)
		}
		if ctx.HasLimit && ctx.Limit > 0 {
			return fmt.Sprintf("? (?%s%d)", sep, ctx.Limit)
		}
		return "?"
	}
	prefix := ""
	if ctx.Estimated {
		prefix = "~"
	}
	return fmt.Sprintf("%s%.0f%% (%s%d%s%d)", prefix, ctx.UsedPct, prefix, ctx.Used, sep, ctx.Limit)
}

func formatContextDiagnosticsLines(d *hud.ContextDiagnostics, sess *hud.SessionMeta, tr port.Translator, loc string) []string {
	if d == nil {
		return nil
	}
	var lines []string
	var parts []string
	if d.BudgetMode != "" {
		parts = append(parts, "mode="+layout.RedactText(d.BudgetMode))
	}
	if d.ReconcileState != "" {
		parts = append(parts, "state="+layout.RedactText(d.ReconcileState))
	}
	if d.EffectiveLimit > 0 || d.EffectiveLimitSource != "" {
		parts = append(parts, fmt.Sprintf("effective=%d (%s)", d.EffectiveLimit, nonEmptyOr(layout.RedactText(d.EffectiveLimitSource), "unknown")))
	}
	if d.PhysicalLimit > 0 || d.PhysicalLimitSource != "" {
		parts = append(parts, fmt.Sprintf("physical=%d (%s)", d.PhysicalLimit, nonEmptyOr(layout.RedactText(d.PhysicalLimitSource), "unknown")))
	}
	if d.CompactTriggerTokens > 0 {
		tPfx := ""
		if d.CompactTriggerEstimated {
			tPfx = "~"
		}
		parts = append(parts, fmt.Sprintf("%s=%s%d", tText(tr, loc, "inspect.label.trigger", "Trigger"), tPfx, d.CompactTriggerTokens))
	}
	if d.AutoCompactDisabled {
		parts = append(parts, "autoCompact=disabled")
	}
	if strings.TrimSpace(d.OverrideRaw) != "" {
		parts = append(parts, "override="+layout.RedactText(d.OverrideRaw))
	}
	if len(parts) > 0 {
		lines = append(lines, fmt.Sprintf("%s: %s", tText(tr, loc, "inspect.label.budget", "Context Budget"), strings.Join(parts, " | ")))
	}

	switch d.EffectiveLimitSource {
	case "pi_oversized_reserve":
		lines = append(lines, "  "+tText(tr, loc, "inspect.diag.pi_oversized_reserve", "Pi reserveTokens >= context window; falling back to physical window display"))
	case "pi_invalid_settings":
		lines = append(lines, "  "+tText(tr, loc, "inspect.diag.pi_invalid_settings", "Pi compaction settings invalid; falling back to physical window display"))
	}

	if d.Orchestrator != nil {
		lines = append(lines, fmt.Sprintf("%s: planner=%d | executor=%d | active=%s",
			tText(tr, loc, "inspect.label.orchestrator", "Orchestrator"),
			d.Orchestrator.PlannerLimit,
			d.Orchestrator.ExecutorLimit,
			nonEmptyOr(layout.RedactText(d.Orchestrator.ActiveRole), "-"),
		))
	}

	compactions := 0
	if sess != nil {
		compactions = sess.Compactions
	}
	if d.CompactedActive || d.CompactionEstimatedUsed > 0 || compactions > 0 {
		var cParts []string
		cParts = append(cParts, fmt.Sprintf("active=%v", d.CompactedActive))
		if d.CompactionEstimatedUsed > 0 {
			cParts = append(cParts, fmt.Sprintf("est=~%d", d.CompactionEstimatedUsed))
		}
		if compactions > 0 {
			cParts = append(cParts, fmt.Sprintf("count=%d", compactions))
		}
		lines = append(lines, fmt.Sprintf("%s: %s", tText(tr, loc, "inspect.label.compaction", "Compaction"), strings.Join(cParts, " | ")))
	}

	if tb := d.TokenBreakdown; tb != nil && tb.Total > 0 {
		src := nonEmptyOr(layout.RedactText(tb.Source), "agy_db")
		lines = append(lines, fmt.Sprintf("%s (%s): system=%d tools=%d mcp=%d rules=%d skills=%d subagents=%d messages=%d workflows=%d plugins=%d flows=%d (fixed=%d total=%d)",
			tText(tr, loc, "inspect.label.breakdown", "Context Breakdown"),
			src,
			tb.System, tb.Tools, tb.MCP, tb.Rules, tb.Skills, tb.Subagents, tb.Messages, tb.Workflows, tb.Plugins, tb.Flows,
			tb.FixedOverhead, tb.Total,
		))
	}
	return lines
}

func formatInspectTokensLine(t *hud.TokenStats) string {
	if t == nil {
		return "-"
	}
	parts := []string{
		fmt.Sprintf("total=%d", t.Total),
		fmt.Sprintf("in=%d", t.Input),
	}
	if t.HasUncachedInput || t.UncachedInput > 0 {
		parts = append(parts, fmt.Sprintf("uncached=%d", t.UncachedInput))
	}
	parts = append(parts, fmt.Sprintf("out=%d", t.Output))
	if t.CacheRead > 0 || t.CacheWrite > 0 {
		parts = append(parts, fmt.Sprintf("cache_r=%d", t.CacheRead), fmt.Sprintf("cache_w=%d", t.CacheWrite))
	}
	if t.Reasoning > 0 {
		parts = append(parts, fmt.Sprintf("reasoning=%d", t.Reasoning))
	}
	if t.SpeedTokSec > 0 {
		parts = append(parts, fmt.Sprintf("speed=%.1f tok/s", t.SpeedTokSec))
	}
	return strings.Join(parts, "  ")
}

func formatInspectMCPLine(m *hud.MCPInfo) string {
	if m == nil {
		return "-"
	}
	out := fmt.Sprintf("servers=%d  errors=%d", m.ServerCount, m.ErrorCount)
	if len(m.UsedServers) > 0 {
		clean := make([]string, 0, len(m.UsedServers))
		for _, s := range m.UsedServers {
			if rs := layout.RedactText(s); rs != "" {
				clean = append(clean, rs)
			}
		}
		if len(clean) > 0 {
			out += "  used=[" + strings.Join(clean, ", ") + "]"
		}
	}
	return out
}
