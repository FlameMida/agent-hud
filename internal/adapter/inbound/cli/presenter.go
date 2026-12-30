package cli

import (
	"io"
	"strings"

	"charm.land/lipgloss/v2"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/i18n"
	"github.com/FlameMida/agent-hud/internal/domain/layout"
	"github.com/FlameMida/agent-hud/internal/port"
)

// cliPresenter renders modern concise, 5-locale human-readable CLI output
// with independent per-stream TTY coloring and NO_COLOR != "" / TERM=dumb plain fallback.
// It NEVER modifies or overrides application-service exit codes.
type cliPresenter struct {
	stdout   io.Writer
	stderr   io.Writer
	outColor bool
	errColor bool
	tr       port.Translator
	locale   string
	verbose  bool

	stOK     lipgloss.Style
	stWarn   lipgloss.Style
	stCrit   lipgloss.Style
	stAccent lipgloss.Style
	stCyan   lipgloss.Style
	stMuted  lipgloss.Style
	stBold   lipgloss.Style
	stBadge  lipgloss.Style
}

func newCLIPresenter(stdout, stderr io.Writer, env map[string]string, tr port.Translator, locale string, verbose bool) *cliPresenter {
	if tr == nil {
		tr, _ = i18n.NewEmbedTranslator("")
	}
	if strings.TrimSpace(locale) == "" {
		locale = "en"
	}
	return &cliPresenter{
		stdout:   stdout,
		stderr:   stderr,
		outColor: streamSupportsColor(stdout, env),
		errColor: streamSupportsColor(stderr, env),
		tr:       tr,
		locale:   locale,
		verbose:  verbose,
		stOK:     lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("#9ece6a")),
		stWarn:   lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("#e0af68")),
		stCrit:   lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("#f7768e")),
		stAccent: lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("#7aa2f7")),
		stCyan:   lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("#7dcfff")),
		stMuted:  lipgloss.NewStyle().Foreground(lipgloss.Color("#7982a9")),
		stBold:   lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("#e6ebf5")),
		stBadge:  lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("#7aa2f7")).Background(lipgloss.Color("#223454")).Padding(0, 1),
	}
}

func (p *cliPresenter) t(key string, data map[string]any) string {
	if p.tr != nil {
		return p.tr.Text(p.locale, key, data)
	}
	return key
}

func (p *cliPresenter) tryT(key string, data map[string]any) (string, bool) {
	if p.tr == nil {
		return "", false
	}
	val := p.tr.Text(p.locale, key, data)
	if val == "" || val == key {
		return "", false
	}
	return val, true
}

func (p *cliPresenter) outS(st lipgloss.Style, s string) string {
	if !p.outColor || s == "" {
		return s
	}
	return st.Render(s)
}

func (p *cliPresenter) errS(st lipgloss.Style, s string) string {
	if !p.errColor || s == "" {
		return s
	}
	return st.Render(s)
}

func (p *cliPresenter) writeOut(s string) {
	if p.stdout == nil || s == "" {
		return
	}
	_, _ = io.WriteString(p.stdout, s)
}

func (p *cliPresenter) writeErr(s string) {
	if p.stderr == nil || s == "" {
		return
	}
	_, _ = io.WriteString(p.stderr, s)
}

func (p *cliPresenter) okMark() string   { return p.outS(p.stOK, "✓") }
func (p *cliPresenter) warnMark() string { return p.outS(p.stWarn, "!") }
func (p *cliPresenter) critMark() string { return p.outS(p.stCrit, "✗") }
func (p *cliPresenter) upMark() string   { return p.outS(p.stAccent, "↑") }
func (p *cliPresenter) skipMark() string { return p.outS(p.stMuted, "–") }
func (p *cliPresenter) dotMark() string  { return p.outS(p.stMuted, "·") }
func (p *cliPresenter) arrow() string    { return p.outS(p.stAccent, "→") }

func (p *cliPresenter) hostLabel(host string) string {
	h := strings.ToLower(strings.TrimSpace(host))
	if lbl, ok := p.tryT("cli.out.host."+h, nil); ok {
		return lbl
	}
	return h
}

func formatVersionLabel(v string) string {
	s := strings.TrimSpace(v)
	if s == "" {
		return ""
	}
	if strings.EqualFold(s, "dev") || strings.HasPrefix(s, "v") {
		return s
	}
	return "v" + s
}

func joinLocalizedColon(rawPrefix, styledPrefix, detail string) string {
	if detail == "" {
		return styledPrefix
	}
	if strings.HasSuffix(rawPrefix, "：") {
		return styledPrefix + detail
	}
	return styledPrefix + " " + detail
}

func redactSafeText(raw string) string {
	return layout.RedactText(raw)
}

func redactSafePath(raw string) string {
	if raw == "" {
		return ""
	}
	d, _ := layout.RedactPathSensitive(raw)
	return d
}

func (p *cliPresenter) formatListSep() string {
	switch p.locale {
	case "zh-CN", "zh-TW", "ja":
		return "、"
	default:
		return ", "
	}
}

func (p *cliPresenter) shortSHA(sha string) string {
	s := strings.TrimSpace(sha)
	if len(s) > 12 {
		return s[:8] + "…" + s[len(s)-4:]
	}
	return s
}

// isHostSafelyFoldable implements the shared strict positive allowlist used by
// doctor and init --detect to fold genuinely absent, conflict-free hosts.
func isHostSafelyFoldable(h port.HostCheck, backupExists bool) bool {
	if backupExists || h.Detected || h.Wired || h.HooksWired || h.ForeignOwner || h.WireStatePresent || h.WireStateDrift {
		return false
	}
	if h.Ownership != "" && h.Ownership != "none" {
		return false
	}
	if h.StatusMessage != "" && h.StatusMessage != "not detected" && h.StatusMessage != "not wired" {
		return false
	}
	if strings.TrimSpace(h.SkillError) != "" {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(h.Host)) {
	case "pi":
		return h.SkillStatus == "" || h.SkillStatus == "bundled_pi"
	case "claude", "agy", "codex":
		return h.SkillStatus == "" || h.SkillStatus == "missing" || h.SkillStatus == "skipped_opt_out" || h.SkillStatus == "not_installed"
	default:
		return false
	}
}
