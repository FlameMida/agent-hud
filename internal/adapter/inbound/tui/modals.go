package tui

import (
	"strings"

	"charm.land/lipgloss/v2"

	"github.com/maverick/agent-hud/internal/port"
)

func renderModalOverlay(tr port.Translator, styles ThemeStyles, locale, kind string, width int) string {
	boxW := 66
	if width > 0 && width-6 < boxW {
		boxW = width - 6
	}
	if boxW < 36 {
		boxW = 36
	}

	var title, body string
	var actions []string

	switch kind {
	case "conflict":
		title = "⚠ " + tText(tr, locale, "tui.modal.conflict.title", "External Configuration Conflict Detected")
		body = tText(tr, locale, "tui.modal.conflict.body", "The config file on disk changed since it was loaded (SHA-256 mismatch).")
		actions = []string{
			styles.ChipActive.Render(tText(tr, locale, "tui.modal.conflict.reload", "[R] Reload Latest")),
			styles.Warn.Render(tText(tr, locale, "tui.modal.conflict.force", "[F] Backup & Force Save")),
			styles.Chip.Render(tText(tr, locale, "tui.modal.conflict.cancel", "[Esc] Cancel")),
		}
	case "quit":
		title = tText(tr, locale, "tui.modal.quit.title", "Unsaved Changes")
		body = tText(tr, locale, "tui.modal.quit.body", "You have unsaved configuration changes.")
		actions = []string{
			styles.ChipActive.Render(tText(tr, locale, "tui.modal.quit.save", "[S] Save & Quit")),
			styles.Critical.Render(tText(tr, locale, "tui.modal.quit.discard", "[D] Discard & Quit")),
			styles.Chip.Render(tText(tr, locale, "tui.modal.quit.cancel", "[Esc] Continue Editing")),
		}
	case "help":
		title = tText(tr, locale, "tui.modal.help.title", "Keyboard Shortcuts")
		body = tText(tr, locale, "tui.modal.help.body", "1-7: Switch section | Ctrl+S: Save | Ctrl+Z: Undo | q: Quit")
		actions = []string{
			styles.ChipActive.Render("[Esc / ? / Enter] Close"),
		}
	default:
		return ""
	}

	content := strings.Join([]string{
		styles.ModalTitle.Render(title),
		"",
		lipgloss.NewStyle().Width(boxW - 6).Render(body),
		"",
		strings.Join(actions, "  "),
	}, "\n")

	box := styles.ModalBox.Width(boxW).Render(content)
	if width > boxW {
		return lipgloss.PlaceHorizontal(width, lipgloss.Center, box)
	}
	return box
}
