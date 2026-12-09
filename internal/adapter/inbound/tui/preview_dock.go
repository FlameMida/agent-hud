package tui

import (
	"context"
	"strings"

	"github.com/FlameMida/agent-hud/internal/domain/config"
	"github.com/FlameMida/agent-hud/internal/port"
)

// PreviewDock renders the top full-width dual-width (Wide 120 + Narrow 80), 4-host,
// and Codex UiTree JSON live preview bar driven strictly from in-memory DraftProfile.
type PreviewDock struct {
	HostIdx    int
	Format     string // "ansi" | "uitree"
	CompactTab int    // 0: Wide 120, 1: Narrow 80, 2: UiTree
	Animator   LoadAnimator
}

// NewPreviewDock constructs a PreviewDock with default host "claude" and ANSI format.
func NewPreviewDock(reducedMotion bool) PreviewDock {
	return PreviewDock{
		HostIdx: 0,
		Format:  "ansi",
		Animator: LoadAnimator{
			Enabled:       false,
			ReducedMotion: reducedMotion,
		},
	}
}

// Host returns the currently selected preview host ID.
func (d PreviewDock) Host() string {
	if d.HostIdx < 0 || d.HostIdx >= len(SupportedHosts) {
		return "claude"
	}
	return SupportedHosts[d.HostIdx]
}

// SetHost switches preview to a specific host ID if valid.
func (d *PreviewDock) SetHost(hostID string) {
	for i, h := range SupportedHosts {
		if h == hostID {
			d.HostIdx = i
			return
		}
	}
}

// CycleHost advances to the next host in SupportedHosts order (claude, agy, pi, codex, kimi, qwen, cursor, grok, copilot).
func (d *PreviewDock) CycleHost() {
	d.HostIdx = (d.HostIdx + 1) % len(SupportedHosts)
}

// ToggleFormat toggles between ANSI preview and Codex UiTree JSON preview.
func (d *PreviewDock) ToggleFormat() {
	if d.Format == "uitree" {
		d.Format = "ansi"
		if d.CompactTab == 2 {
			d.CompactTab = 0
		}
	} else {
		d.Format = "uitree"
		d.CompactTab = 2
	}
}

// CycleCompactTab cycles between Wide 120, Narrow 80, and UiTree tabs in compact-height terminals (<32 rows).
func (d *PreviewDock) CycleCompactTab() {
	d.CompactTab = (d.CompactTab + 1) % 3
}

// Render renders the preview dock using PreviewUseCase with zero disk I/O.
func (d PreviewDock) Render(
	ctx context.Context,
	previewSvc port.PreviewUseCase,
	tr port.Translator,
	styles ThemeStyles,
	locale string,
	draft config.Profile,
	termWidth, termHeight int,
	singleLineCompact bool,
) string {
	if termWidth <= 0 {
		termWidth = 120
	}
	innerW := termWidth - 4
	if innerW < 40 {
		innerW = 40
	}

	host := d.Host()
	compactHeight := singleLineCompact || (termHeight > 0 && termHeight < 32)

	// Top controls header line inside preview dock.
	var hostPills []string
	for _, h := range SupportedHosts {
		if h == host {
			hostPills = append(hostPills, styles.ChipActive.Render(h))
		} else {
			hostPills = append(hostPills, styles.Chip.Render(h))
		}
	}

	fmtLabel := "ANSI"
	if d.Format == "uitree" {
		fmtLabel = "UiTree"
	}
	var motionBadge string
	if d.Animator.ReducedMotion {
		motionBadge = styles.ChipLocked.Render("⊘ " + tText(tr, locale, "tui.reduced_motion", "Reduced Motion"))
	} else if d.Animator.Enabled {
		motionBadge = styles.BadgeAccent.Render(d.Animator.SpinnerGlyph() + " " + tText(tr, locale, "tui.preview.motion_on", "Live Load: ON"))
	} else {
		motionBadge = styles.Chip.Render("▶ " + tText(tr, locale, "tui.preview.motion_off", "Live Load: OFF"))
	}

	var metaTokens []string
	if singleLineCompact {
		metaTokens = []string{
			styles.Accent.Render(tText(tr, locale, "tui.preview.title", "Live HUD Preview")),
			styles.ChipActive.Render(host),
		}
	} else {
		metaTokens = []string{
			styles.Accent.Render(tText(tr, locale, "tui.preview.title", "Live HUD Preview")),
			styles.Muted.Render(tText(tr, locale, "tui.preview.host", "Host")+":") + " " + strings.Join(hostPills, " "),
			"[f] " + styles.Chip.Render(fmtLabel),
			"[a] " + motionBadge,
		}
	}
	metaLine := wrapChips(metaTokens, termWidth-2)

	renderCanvas := func(targetHost string, width int, format string) string {
		if previewSvc == nil {
			return styles.Muted.Render("(preview unavailable)")
		}
		pCopy := config.CloneProfile(draft)
		req := port.PreviewRequest{
			HostID:        targetHost,
			Width:         width,
			Format:        format,
			DraftProfile:  &pCopy,
			StateOverride: d.Animator.BuildStateOverride(targetHost, width),
		}
		out, err := previewSvc.Preview(ctx, req)
		if err != nil {
			return styles.Critical.Render("preview error: " + err.Error())
		}
		s := strings.TrimRight(string(out), "\n")
		if format == "uitree" {
			lines := strings.Split(s, "\n")
			maxLines := 6
			if compactHeight {
				maxLines = 4
			}
			if len(lines) > maxLines {
				lines = append(lines[:maxLines], styles.Muted.Render("... (truncated)"))
			}
			return strings.Join(lines, "\n")
		}
		return s
	}

	var sections []string
	sections = append(sections, metaLine)

	if singleLineCompact {
		w := minInt(120, innerW-4)
		if w < 40 {
			w = 40
		}
		sections = append(sections, styles.PreviewBox.Width(innerW).Render(renderCanvas(host, w, "ansi")))
	} else if compactHeight {
		// Auto-collapsed single-tab preview bar for terminals < 32 rows.
		tabs := []string{
			tText(tr, locale, "tui.preview.wide", "Wide 120"),
			tText(tr, locale, "tui.preview.narrow", "Narrow 80"),
			tText(tr, locale, "tui.preview.uitree", "UiTree JSON"),
		}
		var renderedTabs []string
		for i, lbl := range tabs {
			if i == d.CompactTab {
				renderedTabs = append(renderedTabs, styles.ChipActive.Render(lbl))
			} else {
				renderedTabs = append(renderedTabs, styles.Chip.Render(lbl))
			}
		}
		sections = append(sections, strings.Join(renderedTabs, " ")+"  "+styles.Muted.Render("[t] Tab"))

		switch d.CompactTab {
		case 1:
			w := minInt(80, innerW-4)
			if w < 40 {
				w = 40
			}
			sections = append(sections, styles.PreviewNarrow.Width(minInt(innerW, w+4)).Render(renderCanvas(host, w, "ansi")))
		case 2:
			sections = append(sections, styles.PreviewBox.Width(innerW).Render(renderCanvas("codex", minInt(innerW-4, 120), "uitree")))
		default:
			w := minInt(120, innerW-4)
			if w < 40 {
				w = 40
			}
			sections = append(sections, styles.PreviewBox.Width(innerW).Render(renderCanvas(host, w, "ansi")))
		}
	} else if d.Format == "uitree" {
		sections = append(sections, styles.Muted.Render(tText(tr, locale, "tui.preview.uitree", "UiTree JSON")+" (codex)"))
		sections = append(sections, styles.PreviewBox.Width(innerW).Render(renderCanvas("codex", minInt(innerW, 120), "uitree")))
	} else {
		wideW := 120
		if innerW-4 < wideW {
			wideW = innerW - 4
		}
		if wideW < 40 {
			wideW = 40
		}
		narrowW := 80
		if innerW-4 < narrowW {
			narrowW = innerW - 4
		}
		if narrowW < 40 {
			narrowW = 40
		}
		sections = append(sections,
			styles.Muted.Render(tText(tr, locale, "tui.preview.wide", "Wide 120")),
			styles.PreviewBox.Width(innerW).Render(renderCanvas(host, wideW, "ansi")),
			styles.Muted.Render(tText(tr, locale, "tui.preview.narrow", "Narrow 80")),
			styles.PreviewNarrow.Width(minInt(innerW, 86)).Render(renderCanvas(host, narrowW, "ansi")),
		)
	}

	return strings.Join(sections, "\n")
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
