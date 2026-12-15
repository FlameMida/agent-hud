package tui

import (
	"context"
	"strings"

	"charm.land/lipgloss/v2"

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

// CycleHost advances to the next host in claude -> agy -> pi -> codex.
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

// CycleCompactTab cycles between Wide 120, Narrow 80, and UiTree tabs and keeps Format in sync.
func (d *PreviewDock) CycleCompactTab() {
	d.CompactTab = (d.CompactTab + 1) % 3
	if d.CompactTab == 2 {
		d.Format = "uitree"
	} else {
		d.Format = "ansi"
	}
}

// Render renders the preview dock using PreviewUseCase with zero disk I/O, strictly bounded to
// (termWidth x maxBoxH). Returns "" when the physical canvas cannot hold a preview box so outer
// layouts can omit the block cleanly without leaving ghost blank lines.
func (d PreviewDock) Render(
	ctx context.Context,
	previewSvc port.PreviewUseCase,
	tr port.Translator,
	styles ThemeStyles,
	locale string,
	draft config.Profile,
	env map[string]string,
	termWidth, termHeight, maxBoxH int,
	singleLineCompact bool,
) string {
	if termWidth <= 0 || maxBoxH <= 0 {
		return ""
	}

	host := d.Host()
	compactHeight := singleLineCompact || (termHeight > 0 && termHeight < 32)

	// Top controls header line inside preview dock.
	var metaLine string
	if termWidth < 24 {
		metaLine = clipLineVisible(styles.Accent.Render(tText(tr, locale, "tui.preview.title", "Live HUD Preview")), termWidth)
	} else {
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
		wrappedMeta := wrapChipLines(metaTokens, termWidth)
		if maxBoxH <= 6 && len(wrappedMeta) > 1 {
			wrappedMeta = wrappedMeta[:1]
		}
		for i := range wrappedMeta {
			wrappedMeta[i] = clipLineVisible(wrappedMeta[i], termWidth)
		}
		metaLine = strings.Join(wrappedMeta, "\n")
	}

	metaH := blockLines(metaLine)
	remH := maxBoxH - metaH
	if remH <= 0 {
		return ""
	}

	renderBox := func(boxStyle lipgloss.Style, boxW, boxMaxH int, targetHost string, reqWidth int, format string) string {
		if boxW > termWidth {
			boxW = termWidth
		}
		canvasW := boxW - boxStyle.GetHorizontalFrameSize()
		maxContentLines := boxMaxH - boxStyle.GetVerticalFrameSize()
		if canvasW <= 0 || maxContentLines <= 0 || reqWidth <= 0 {
			return ""
		}

		var raw string
		if previewSvc == nil {
			raw = styles.Muted.Render("(preview unavailable)")
		} else {
			pCopy := config.CloneProfile(draft)
			req := port.PreviewRequest{
				HostID:        targetHost,
				Width:         reqWidth,
				Format:        format,
				DraftProfile:  &pCopy,
				StateOverride: d.Animator.BuildStateOverride(targetHost, reqWidth),
				Env:           env,
			}
			out, err := previewSvc.Preview(ctx, req)
			if err != nil {
				raw = styles.Critical.Render("preview error: " + err.Error())
			} else {
				raw = strings.TrimRight(string(out), "\n")
			}
		}

		var contentLines []string
		if format == "uitree" {
			wrapped := hardWrapPlain(raw, canvasW)
			capLines := maxContentLines
			if capLines > 10 && !compactHeight {
				capLines = 10
			}
			if len(wrapped) > capLines {
				if capLines == 1 {
					wrapped = []string{clipLineVisible(truncateVisible(wrapped[0], canvasW), canvasW)}
				} else {
					truncLine := clipLineVisible(styles.Muted.Render(truncateVisible("... (truncated)", canvasW)), canvasW)
					wrapped = append(wrapped[:capLines-1], truncLine)
				}
			}
			contentLines = wrapped
		} else {
			rawLines := strings.Split(raw, "\n")
			if len(rawLines) > maxContentLines {
				// Preserve configured leading paddingTop blank lines whenever at least one
				// non-empty HUD row still fits within maxContentLines; only trim excess
				// leading blanks when the box would otherwise appear completely empty.
				firstNonEmpty := -1
				for i, ln := range rawLines {
					if strings.TrimSpace(stripANSISeq(ln)) != "" {
						firstNonEmpty = i
						break
					}
				}
				if firstNonEmpty >= maxContentLines {
					drop := firstNonEmpty - maxContentLines + 1
					rawLines = rawLines[drop:]
				}
				rawLines = rawLines[:maxContentLines]
			}
			contentLines = make([]string, len(rawLines))
			for i, ln := range rawLines {
				contentLines[i] = clipLineVisible(ln, canvasW)
			}
		}

		rendered := boxStyle.Width(boxW).Render(strings.Join(contentLines, "\n"))
		lines := strings.Split(rendered, "\n")
		if len(lines) > boxMaxH {
			lines = lines[:boxMaxH]
		}
		for i := range lines {
			lines[i] = clipLineVisible(lines[i], termWidth)
		}
		return strings.Join(lines, "\n")
	}

	boxW := termWidth
	narrowBoxW := minInt(termWidth, 80+styles.PreviewNarrow.GetHorizontalFrameSize())

	renderCompactSingleTab := func(availH int) string {
		tabs := []string{
			tText(tr, locale, "tui.preview.wide", "Wide 120"),
			tText(tr, locale, "tui.preview.narrow", "Narrow 80"),
			tText(tr, locale, "tui.preview.uitree", "UiTree JSON"),
		}
		var tabLine string
		if termWidth < 24 {
			activeTab := tabs[0]
			if d.CompactTab >= 0 && d.CompactTab < len(tabs) {
				activeTab = tabs[d.CompactTab]
			}
			tabLine = clipLineVisible(styles.ChipActive.Render(activeTab)+" [t]", termWidth)
		} else {
			var renderedTabs []string
			for i, lbl := range tabs {
				if i == d.CompactTab {
					renderedTabs = append(renderedTabs, styles.ChipActive.Render(lbl))
				} else {
					renderedTabs = append(renderedTabs, styles.Chip.Render(lbl))
				}
			}
			tabLine = clipLineVisible(strings.Join(renderedTabs, " ")+"  "+styles.Muted.Render("[t] Tab"), termWidth)
		}
		boxBudget := availH - blockLines(tabLine)
		var box string
		switch d.CompactTab {
		case 1:
			box = renderBox(styles.PreviewNarrow, narrowBoxW, boxBudget, host, 80, "ansi")
		case 2:
			box = renderBox(styles.PreviewBox, boxW, boxBudget, "codex", 120, "uitree")
		default:
			box = renderBox(styles.PreviewBox, boxW, boxBudget, host, 120, "ansi")
		}
		if box == "" {
			return ""
		}
		return strings.Join([]string{metaLine, tabLine, box}, "\n")
	}

	if singleLineCompact {
		box := renderBox(styles.PreviewBox, boxW, remH, host, 120, "ansi")
		if box == "" {
			return ""
		}
		return metaLine + "\n" + box
	}

	if compactHeight {
		return renderCompactSingleTab(remH)
	}

	if d.Format == "uitree" {
		lbl := clipLineVisible(styles.Muted.Render(tText(tr, locale, "tui.preview.uitree", "UiTree JSON")+" (codex)"), termWidth)
		box := renderBox(styles.PreviewBox, boxW, remH-1, "codex", 120, "uitree")
		if box == "" {
			return ""
		}
		return strings.Join([]string{metaLine, lbl, box}, "\n")
	}

	// Dual-width ANSI preview (Wide 120 + Narrow 80). Need room for 2 labels + 2 boxes (>= 2 + 2*(frame+1)).
	minDualH := 2 + styles.PreviewBox.GetVerticalFrameSize() + 1 + styles.PreviewNarrow.GetVerticalFrameSize() + 1
	if remH < minDualH {
		return renderCompactSingleTab(remH)
	}

	boxesBudget := remH - 2
	wideBudget := (boxesBudget + 1) / 2
	wideBox := renderBox(styles.PreviewBox, boxW, wideBudget, host, 120, "ansi")
	if wideBox == "" {
		return ""
	}
	narrowBudget := boxesBudget - blockLines(wideBox)
	narrowBox := renderBox(styles.PreviewNarrow, narrowBoxW, narrowBudget, host, 80, "ansi")
	if narrowBox == "" {
		return strings.Join([]string{
			metaLine,
			clipLineVisible(styles.Muted.Render(tText(tr, locale, "tui.preview.wide", "Wide 120")), termWidth),
			wideBox,
		}, "\n")
	}

	return strings.Join([]string{
		metaLine,
		clipLineVisible(styles.Muted.Render(tText(tr, locale, "tui.preview.wide", "Wide 120")), termWidth),
		wideBox,
		clipLineVisible(styles.Muted.Render(tText(tr, locale, "tui.preview.narrow", "Narrow 80")), termWidth),
		narrowBox,
	}, "\n")
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
