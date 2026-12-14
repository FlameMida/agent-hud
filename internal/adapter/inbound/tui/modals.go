package tui

import (
	"strings"

	"charm.land/lipgloss/v2"

	"github.com/FlameMida/agent-hud/internal/port"
)

func renderModalOverlay(tr port.Translator, styles ThemeStyles, locale, kind string, width, maxH int) string {
	var title string
	var bodyLines []string
	var actions []string

	switch kind {
	case "conflict":
		title = "⚠ " + tText(tr, locale, "tui.modal.conflict.title", "External Configuration Conflict Detected")
		bodyLines = []string{tText(tr, locale, "tui.modal.conflict.body", "The config file on disk changed since it was loaded (SHA-256 mismatch).")}
		actions = []string{
			styles.ChipActive.Render(tText(tr, locale, "tui.modal.conflict.reload", "[R] Reload Latest")),
			styles.Warn.Render(tText(tr, locale, "tui.modal.conflict.force", "[F] Backup & Force Save")),
			styles.Chip.Render(tText(tr, locale, "tui.modal.conflict.cancel", "[Esc] Cancel")),
		}
	case "quit":
		title = tText(tr, locale, "tui.modal.quit.title", "Unsaved Changes")
		bodyLines = []string{tText(tr, locale, "tui.modal.quit.body", "You have unsaved configuration changes.")}
		actions = []string{
			styles.ChipActive.Render(tText(tr, locale, "tui.modal.quit.save", "[S] Save & Quit")),
			styles.Critical.Render(tText(tr, locale, "tui.modal.quit.discard", "[D] Discard & Quit")),
			styles.Chip.Render(tText(tr, locale, "tui.modal.quit.cancel", "[Esc] Continue Editing")),
		}
	case "help":
		title = tText(tr, locale, "tui.modal.help.title", "Keyboard Shortcuts")
		bodyLines = []string{tText(tr, locale, "tui.modal.help.body", "1-7: Switch section | Ctrl+S: Save | Ctrl+Z: Undo | q: Quit")}
		actions = []string{
			styles.ChipActive.Render(tText(tr, locale, "tui.modal.help.close", "[Esc / ? / Enter] Close")),
		}
	default:
		return ""
	}

	return renderBoundedModalBox(styles, title, bodyLines, actions, 66, width, maxH)
}

// renderBoundedModalBox renders a modal dialog strictly bounded to (width x maxH) without any
// hardcoded minimum width clamp, degrading padding/border cleanly on tiny viewports (e.g. 16x10).
func renderBoundedModalBox(styles ThemeStyles, title string, bodyLines []string, actions []string, preferredMaxW, width, maxH int) string {
	if width <= 0 || maxH <= 0 {
		return ""
	}
	boxW := preferredMaxW
	if width > 6 {
		if width-2 < boxW {
			boxW = width - 2
		}
	} else if width < boxW {
		boxW = width
	}
	if boxW > width {
		boxW = width
	}

	boxStyle := styles.ModalBox
	switch {
	case boxW < 6 || maxH < 3:
		boxStyle = lipgloss.NewStyle()
	case boxW < 20 || maxH < 7:
		boxStyle = boxStyle.Padding(0, 0)
	case maxH < 11:
		boxStyle = boxStyle.Padding(0, 1)
	}

	innerW := boxW - boxStyle.GetHorizontalFrameSize()
	innerH := maxH - boxStyle.GetVerticalFrameSize()
	if innerW <= 0 || innerH <= 0 {
		return clipLineVisible(styles.ModalTitle.Render(title), width)
	}

	titleLine := clipLineVisible(styles.ModalTitle.Render(title), innerW)

	var wrappedBody []string
	for _, bl := range bodyLines {
		if bl == "" {
			wrappedBody = append(wrappedBody, "")
			continue
		}
		rendered := lipgloss.NewStyle().Width(innerW).Render(bl)
		for _, ln := range strings.Split(rendered, "\n") {
			wrappedBody = append(wrappedBody, clipLineVisible(ln, innerW))
		}
	}

	actionLines := wrapChipLines(actions, innerW)
	for i := range actionLines {
		actionLines[i] = clipLineVisible(actionLines[i], innerW)
	}

	// Assemble lines fitting strictly within innerH, prioritizing title and actions when tight.
	var contentLines []string
	fullCount := 1 + 1 + len(wrappedBody) + 1 + len(actionLines)
	if fullCount <= innerH {
		contentLines = append(contentLines, titleLine, "")
		contentLines = append(contentLines, wrappedBody...)
		contentLines = append(contentLines, "")
		contentLines = append(contentLines, actionLines...)
	} else if 1+len(wrappedBody)+len(actionLines) <= innerH {
		contentLines = append(contentLines, titleLine)
		contentLines = append(contentLines, wrappedBody...)
		contentLines = append(contentLines, actionLines...)
	} else {
		contentLines = append(contentLines, titleLine)
		rem := innerH - 1
		// Reserve space for actions first so hotkeys remain visible on tiny screens.
		actTake := len(actionLines)
		if actTake > rem {
			actTake = rem
		}
		bodyTake := rem - actTake
		if bodyTake > len(wrappedBody) {
			bodyTake = len(wrappedBody)
		}
		if bodyTake > 0 {
			contentLines = append(contentLines, wrappedBody[:bodyTake]...)
		}
		if actTake > 0 {
			contentLines = append(contentLines, actionLines[:actTake]...)
		}
	}

	if len(contentLines) > innerH {
		contentLines = contentLines[:innerH]
	}

	rendered := boxStyle.Width(boxW).Render(strings.Join(contentLines, "\n"))
	outLines := strings.Split(rendered, "\n")
	if len(outLines) > maxH {
		outLines = outLines[:maxH]
	}
	for i := range outLines {
		outLines[i] = clipLineVisible(outLines[i], width)
	}
	return strings.Join(outLines, "\n")
}
