package tui

import (
	"fmt"
	"sort"
	"strings"

	"github.com/maverick/agent-hud/internal/domain/config"
)

type layoutFocusArea int

const (
	layoutFocusRows layoutFocusArea = iota
	layoutFocusPalette
	layoutFocusSettings
)

func (m *StudioModel) activeWideRows() []config.RowSpec {
	if len(m.draft.Layout.Rows) > 0 {
		return m.draft.Layout.Rows
	}
	preset := m.draft.Preset
	if preset == "" {
		preset = "full"
	}
	if p, err := config.PresetProfile(preset); err == nil {
		return p.Layout.Rows
	}
	return nil
}

func (m *StudioModel) activeMatrixRows() []config.RowSpec {
	if m.editingNarrowRows {
		if len(m.draft.Layout.Narrow.Rows) > 0 {
			return m.draft.Layout.Narrow.Rows
		}
		return m.activeWideRows()
	}
	return m.activeWideRows()
}

func (m *StudioModel) ensureEditableMatrix() *[]config.RowSpec {
	if m.editingNarrowRows {
		if len(m.draft.Layout.Narrow.Rows) == 0 {
			src := m.activeWideRows()
			cp := make([]config.RowSpec, len(src))
			for i, r := range src {
				cp[i] = config.RowSpec{
					Left:  append([]string(nil), r.Left...),
					Right: append([]string(nil), r.Right...),
				}
			}
			m.draft.Layout.Narrow.Rows = cp
		}
		return &m.draft.Layout.Narrow.Rows
	}
	if len(m.draft.Layout.Rows) == 0 {
		src := m.activeWideRows()
		cp := make([]config.RowSpec, len(src))
		for i, r := range src {
			cp[i] = config.RowSpec{
				Left:  append([]string(nil), r.Left...),
				Right: append([]string(nil), r.Right...),
			}
		}
		m.draft.Layout.Rows = cp
	}
	return &m.draft.Layout.Rows
}

// ModulePlacement returns the 0-based row index and side ("L" or "R") if modID is placed anywhere in the active matrix.
func (m *StudioModel) ModulePlacement(modID string) (rowIdx int, side string, found bool) {
	rows := m.activeMatrixRows()
	for rIdx, r := range rows {
		for _, id := range r.Left {
			if id == modID {
				return rIdx, "L", true
			}
		}
		for _, id := range r.Right {
			if id == modID {
				return rIdx, "R", true
			}
		}
	}
	return -1, "", false
}

// AllPaletteModules returns the 18 built-in module IDs followed by sorted global custom:<name> IDs.
func (m *StudioModel) AllPaletteModules() []string {
	out := make([]string, 0, len(BuiltInModules)+len(m.draft.CustomSegments))
	out = append(out, BuiltInModules...)
	if len(m.draft.CustomSegments) > 0 {
		names := make([]string, 0, len(m.draft.CustomSegments))
		for k := range m.draft.CustomSegments {
			names = append(names, k)
		}
		sort.Strings(names)
		for _, k := range names {
			out = append(out, "custom:"+k)
		}
	}
	return out
}

// TryAddPaletteModule adds modID to the currently selected row ONLY if it is not already placed in any row.
// Enforces global single-use uniqueness across the entire active row matrix.
func (m *StudioModel) TryAddPaletteModule(modID string) bool {
	if strings.TrimSpace(modID) == "" {
		return false
	}
	if _, _, placed := m.ModulePlacement(modID); placed {
		return false
	}
	rowsPtr := m.ensureEditableMatrix()
	rows := *rowsPtr
	if len(rows) == 0 {
		rows = []config.RowSpec{{}}
		m.selectedRow = 0
	}
	if m.selectedRow < 0 {
		m.selectedRow = 0
	}
	if m.selectedRow >= len(rows) {
		m.selectedRow = len(rows) - 1
	}
	rows[m.selectedRow].Left = append(rows[m.selectedRow].Left, modID)
	*rowsPtr = rows
	m.selectedChip = len(rows[m.selectedRow].Left) - 1
	m.recomputeDirty()
	return true
}

func (m *StudioModel) selectedChipLocation() (rowIdx int, isRight bool, localIdx int, modID string, ok bool) {
	rows := m.activeMatrixRows()
	if len(rows) == 0 {
		return 0, false, 0, "", false
	}
	if m.selectedRow < 0 {
		m.selectedRow = 0
	}
	if m.selectedRow >= len(rows) {
		m.selectedRow = len(rows) - 1
	}
	r := rows[m.selectedRow]
	total := len(r.Left) + len(r.Right)
	if total == 0 {
		return m.selectedRow, false, 0, "", false
	}
	idx := m.selectedChip
	if idx < 0 {
		idx = 0
	}
	if idx >= total {
		idx = total - 1
	}
	m.selectedChip = idx
	if idx < len(r.Left) {
		return m.selectedRow, false, idx, r.Left[idx], true
	}
	return m.selectedRow, true, idx - len(r.Left), r.Right[idx-len(r.Left)], true
}

func (m *StudioModel) removeSelectedModule() bool {
	rowIdx, isRight, localIdx, _, ok := m.selectedChipLocation()
	if !ok {
		return false
	}
	rowsPtr := m.ensureEditableMatrix()
	rows := *rowsPtr
	if isRight {
		r := rows[rowIdx].Right
		rows[rowIdx].Right = append(r[:localIdx], r[localIdx+1:]...)
	} else {
		l := rows[rowIdx].Left
		rows[rowIdx].Left = append(l[:localIdx], l[localIdx+1:]...)
	}
	*rowsPtr = rows
	total := len(rows[rowIdx].Left) + len(rows[rowIdx].Right)
	if m.selectedChip >= total && total > 0 {
		m.selectedChip = total - 1
	}
	if total == 0 {
		m.selectedChip = 0
	}
	m.recomputeDirty()
	return true
}

func (m *StudioModel) flipSelectedModuleSide() bool {
	rowIdx, isRight, localIdx, modID, ok := m.selectedChipLocation()
	if !ok {
		return false
	}
	rowsPtr := m.ensureEditableMatrix()
	rows := *rowsPtr
	if isRight {
		r := rows[rowIdx].Right
		rows[rowIdx].Right = append(r[:localIdx], r[localIdx+1:]...)
		rows[rowIdx].Left = append(rows[rowIdx].Left, modID)
		m.selectedChip = len(rows[rowIdx].Left) - 1
	} else {
		l := rows[rowIdx].Left
		rows[rowIdx].Left = append(l[:localIdx], l[localIdx+1:]...)
		rows[rowIdx].Right = append(rows[rowIdx].Right, modID)
		m.selectedChip = len(rows[rowIdx].Left) + len(rows[rowIdx].Right) - 1
	}
	*rowsPtr = rows
	m.recomputeDirty()
	return true
}

func (m *StudioModel) reorderSelectedModule(delta int) bool {
	rowIdx, isRight, localIdx, _, ok := m.selectedChipLocation()
	if !ok {
		return false
	}
	rowsPtr := m.ensureEditableMatrix()
	rows := *rowsPtr
	if isRight {
		s := rows[rowIdx].Right
		target := localIdx + delta
		if target < 0 || target >= len(s) {
			return false
		}
		s[localIdx], s[target] = s[target], s[localIdx]
		rows[rowIdx].Right = s
		m.selectedChip = len(rows[rowIdx].Left) + target
	} else {
		s := rows[rowIdx].Left
		target := localIdx + delta
		if target < 0 || target >= len(s) {
			return false
		}
		s[localIdx], s[target] = s[target], s[localIdx]
		rows[rowIdx].Left = s
		m.selectedChip = target
	}
	*rowsPtr = rows
	m.recomputeDirty()
	return true
}

func (m *StudioModel) addLayoutRow() {
	rowsPtr := m.ensureEditableMatrix()
	*rowsPtr = append(*rowsPtr, config.RowSpec{})
	m.selectedRow = len(*rowsPtr) - 1
	m.selectedChip = 0
	m.recomputeDirty()
}

func (m *StudioModel) deleteCurrentLayoutRow() {
	rowsPtr := m.ensureEditableMatrix()
	rows := *rowsPtr
	if len(rows) <= 1 {
		return
	}
	if m.selectedRow < 0 || m.selectedRow >= len(rows) {
		m.selectedRow = 0
	}
	rows = append(rows[:m.selectedRow], rows[m.selectedRow+1:]...)
	*rowsPtr = rows
	if m.selectedRow >= len(rows) {
		m.selectedRow = len(rows) - 1
	}
	m.selectedChip = 0
	m.recomputeDirty()
}

func (m *StudioModel) toggleHideSegment(modID string) {
	// Initialize from effective list when nil so toggling reflects current preset behavior.
	cur := m.effectiveHideSegments()
	idx := -1
	for i, s := range cur {
		if s == modID {
			idx = i
			break
		}
	}
	var next []string
	if idx >= 0 {
		next = make([]string, 0, len(cur)-1)
		next = append(next, cur[:idx]...)
		next = append(next, cur[idx+1:]...)
	} else {
		next = make([]string, len(cur)+1)
		copy(next, cur)
		next[len(cur)] = modID
	}
	// Preserve explicit non-nil empty slice when all hidden segments are cleared.
	if next == nil {
		next = []string{}
	}
	m.draft.Layout.Narrow.HideSegments = next
	m.recomputeDirty()
}

func (m *StudioModel) effectiveHideSegments() []string {
	if m.draft.Layout.Narrow.HideSegments != nil {
		return m.draft.Layout.Narrow.HideSegments
	}
	preset := m.draft.Preset
	if preset == "" {
		preset = "full"
	}
	if p, err := config.PresetProfile(preset); err == nil {
		return p.Layout.Narrow.HideSegments
	}
	return nil
}

func (m *StudioModel) handleLayoutSectionKey(key string) bool {
	switch key {
	case "m":
		m.editingNarrowRows = !m.editingNarrowRows
		m.selectedRow = 0
		m.selectedChip = 0
		return true
	case "tab":
		m.layoutFocus = (m.layoutFocus + 1) % 3
		return true
	case "shift+tab":
		m.layoutFocus = (m.layoutFocus + 2) % 3
		return true
	case "+":
		m.addLayoutRow()
		return true
	case "-":
		m.deleteCurrentLayoutRow()
		return true
	}

	switch m.layoutFocus {
	case layoutFocusRows:
		rows := m.activeMatrixRows()
		switch key {
		case "up", "k":
			if m.selectedRow > 0 {
				m.selectedRow--
				m.selectedChip = 0
			}
			return true
		case "down", "j":
			if m.selectedRow+1 < len(rows) {
				m.selectedRow++
				m.selectedChip = 0
			}
			return true
		case "left":
			if m.selectedChip > 0 {
				m.selectedChip--
			}
			return true
		case "right", "l":
			if m.selectedRow >= 0 && m.selectedRow < len(rows) {
				total := len(rows[m.selectedRow].Left) + len(rows[m.selectedRow].Right)
				if m.selectedChip+1 < total {
					m.selectedChip++
				}
			}
			return true
		case "[":
			m.reorderSelectedModule(-1)
			return true
		case "]":
			m.reorderSelectedModule(1)
			return true
		case "r":
			m.flipSelectedModuleSide()
			return true
		case "x", "delete", "backspace":
			m.removeSelectedModule()
			return true
		}

	case layoutFocusPalette:
		palette := m.AllPaletteModules()
		if len(palette) == 0 {
			return false
		}
		switch key {
		case "left", "up", "k":
			if m.paletteIdx > 0 {
				m.paletteIdx--
			}
			return true
		case "right", "down", "j", "l":
			if m.paletteIdx+1 < len(palette) {
				m.paletteIdx++
			}
			return true
		case "enter", " ", "space":
			if m.paletteIdx >= 0 && m.paletteIdx < len(palette) {
				if !m.TryAddPaletteModule(palette[m.paletteIdx]) {
					m.setToast(tText(m.deps.Translator, m.locale, "tui.layout.palette_used", "Placed"), true)
				}
			}
			return true
		}

	case layoutFocusSettings:
		switch key {
		case "up", "k":
			if m.layoutSettingIdx > 0 {
				m.layoutSettingIdx--
			}
			return true
		case "down", "j":
			if m.layoutSettingIdx < 2 {
				m.layoutSettingIdx++
			}
			return true
		case "left":
			switch m.layoutSettingIdx {
			case 0: // horizontalPadding
				if m.draft.Layout.HorizontalPadding > 0 {
					m.draft.Layout.HorizontalPadding--
					m.recomputeDirty()
				}
			case 1: // narrow.breakpoint
				bp := m.draft.NarrowBreakpoint()
				if bp > 40 {
					m.draft.Layout.Narrow.Breakpoint = bp - 5
					if m.draft.Layout.Narrow.Breakpoint < 40 {
						m.draft.Layout.Narrow.Breakpoint = 40
					}
					m.recomputeDirty()
				}
			case 2: // hideSegments cursor
				if m.hideSegCursor > 0 {
					m.hideSegCursor--
				}
			}
			return true
		case "right", "l":
			switch m.layoutSettingIdx {
			case 0: // horizontalPadding
				if m.draft.Layout.HorizontalPadding < 20 {
					m.draft.Layout.HorizontalPadding++
					m.recomputeDirty()
				}
			case 1: // narrow.breakpoint
				bp := m.draft.NarrowBreakpoint()
				if bp < 300 {
					m.draft.Layout.Narrow.Breakpoint = bp + 5
					if m.draft.Layout.Narrow.Breakpoint > 300 {
						m.draft.Layout.Narrow.Breakpoint = 300
					}
					m.recomputeDirty()
				}
			case 2: // hideSegments cursor
				mods := m.AllPaletteModules()
				if m.hideSegCursor+1 < len(mods) {
					m.hideSegCursor++
				}
			}
			return true
		case "enter", " ", "space":
			if m.layoutSettingIdx == 2 {
				mods := m.AllPaletteModules()
				if m.hideSegCursor >= 0 && m.hideSegCursor < len(mods) {
					m.toggleHideSegment(mods[m.hideSegCursor])
				}
				return true
			}
		}
	}
	return false
}

func (m *StudioModel) renderLayoutSection(editorW int) string {
	tr := m.deps.Translator
	loc := m.locale

	targetProp := "layout.rows"
	targetLabel := tText(tr, loc, "tui.layout.target_wide", "Wide Rows")
	if m.editingNarrowRows {
		targetProp = "layout.narrow.rows"
		targetLabel = tText(tr, loc, "tui.layout.target_narrow", "Narrow Rows")
	}

	var lines []string
	// Target row matrix indicator (dual-line label + property path)
	lines = append(lines, m.renderFormRow(
		tText(tr, loc, "tui.field.rows_target", "Row Matrix Target"),
		targetProp,
		[]string{
			m.chipStyled(tText(tr, loc, "tui.layout.target_wide", "Wide Rows")+" (layout.rows)", !m.editingNarrowRows),
			m.chipStyled(tText(tr, loc, "tui.layout.target_narrow", "Narrow Rows")+" (layout.narrow.rows)", m.editingNarrowRows),
		},
		editorW,
		m.layoutFocus == layoutFocusRows,
	))

	// Single prominent Action Hint Bar ABOVE all row cards (zero inline buttons inside module chips!).
	selSummary := fmt.Sprintf("%s · %s %d", targetLabel, tText(tr, loc, "tui.layout.row_label", "Row"), m.selectedRow+1)
	if _, isRight, _, modID, ok := m.selectedChipLocation(); ok {
		sideName := tText(tr, loc, "tui.layout.left", "Left")
		if isRight {
			sideName = tText(tr, loc, "tui.layout.right", "Right")
		}
		selSummary = fmt.Sprintf("[%s (%s) · R%d·%s]", moduleDisplayName(tr, loc, modID), modID, m.selectedRow+1, sideName)
	}
	barW := editorW - 2
	if barW < 36 {
		barW = 36
	}
	actionText := selSummary + "\n" + tText(tr, loc, "tui.layout.action_bar", "Actions: [←/→] Select  [[]/[]] Reorder  [r] Flip L/R  [x/Del] Remove  [+/-] Row  [m] Wide/Narrow")
	lines = append(lines, m.styles.ActionBar.Width(barW).Render(actionText))

	// Row cards with clean button-free module chips (localized name + ID only).
	rows := m.activeMatrixRows()
	leftLbl := tText(tr, loc, "tui.layout.left", "Left")
	rightLbl := tText(tr, loc, "tui.layout.right", "Right")
	rowLbl := tText(tr, loc, "tui.layout.row_label", "Row")

	for rIdx, r := range rows {
		var leftChips, rightChips []string
		for i, id := range r.Left {
			lbl := fmt.Sprintf("%s (%s)", moduleDisplayName(tr, loc, id), id)
			if m.layoutFocus == layoutFocusRows && rIdx == m.selectedRow && i == m.selectedChip {
				leftChips = append(leftChips, m.styles.ChipActive.Render(lbl))
			} else {
				leftChips = append(leftChips, m.styles.Chip.Render(lbl))
			}
		}
		for i, id := range r.Right {
			lbl := fmt.Sprintf("%s (%s)", moduleDisplayName(tr, loc, id), id)
			globalIdx := len(r.Left) + i
			if m.layoutFocus == layoutFocusRows && rIdx == m.selectedRow && globalIdx == m.selectedChip {
				rightChips = append(rightChips, m.styles.ChipActive.Render(lbl))
			} else {
				rightChips = append(rightChips, m.styles.ChipRight.Render(lbl))
			}
		}

		leftStr := m.styles.Muted.Render("(empty)")
		if len(leftChips) > 0 {
			leftStr = wrapChips(leftChips, barW-14)
		}
		rightStr := m.styles.Muted.Render("(empty)")
		if len(rightChips) > 0 {
			rightStr = wrapChips(rightChips, barW-14)
		}

		body := fmt.Sprintf("%s\n  %s: %s\n  %s: %s",
			m.styles.FieldLabel.Render(fmt.Sprintf("%s %d", rowLbl, rIdx+1)),
			m.styles.Muted.Render(leftLbl), leftStr,
			m.styles.Muted.Render(rightLbl), rightStr,
		)
		if rIdx == m.selectedRow {
			lines = append(lines, m.styles.RowCardActive.Width(barW).Render(body))
		} else {
			lines = append(lines, m.styles.RowCard.Width(barW).Render(body))
		}
	}

	// Single-use Module Palette below rows.
	palette := m.AllPaletteModules()
	usedLbl := tText(tr, loc, "tui.layout.palette_used", "Placed")
	var palChips []string
	for idx, modID := range palette {
		name := moduleDisplayName(tr, loc, modID)
		rIdx, side, placed := m.ModulePlacement(modID)
		if placed {
			txt := fmt.Sprintf("✓ %s (%s) [%s R%d·%s]", name, modID, usedLbl, rIdx+1, side)
			palChips = append(palChips, m.styles.ChipLocked.Render(txt))
		} else {
			txt := fmt.Sprintf("+ %s (%s)", name, modID)
			if m.layoutFocus == layoutFocusPalette && idx == m.paletteIdx {
				palChips = append(palChips, m.styles.ChipActive.Render(txt))
			} else {
				palChips = append(palChips, m.styles.Chip.Render(txt))
			}
		}
	}
	palContent := m.styles.FieldLabel.Render(tText(tr, loc, "tui.layout.palette_title", "Available Module Palette")) +
		"\n" + wrapChips(palChips, barW-4)
	lines = append(lines, m.styles.PaletteBox.Width(barW).Render(palContent))

	// Layout numeric & narrow hideSegments settings using deterministic 2-column form grid.
	lines = append(lines, m.renderFormRow(
		tText(tr, loc, "tui.field.horizontal_padding", "Horizontal Padding"),
		"layout.horizontalPadding",
		[]string{m.chipStyled(fmt.Sprintf("%d", m.draft.Layout.HorizontalPadding), m.layoutFocus == layoutFocusSettings && m.layoutSettingIdx == 0)},
		editorW,
		m.layoutFocus == layoutFocusSettings && m.layoutSettingIdx == 0,
	))
	lines = append(lines, m.renderFormRow(
		tText(tr, loc, "tui.field.narrow_breakpoint", "Narrow Breakpoint"),
		"layout.narrow.breakpoint",
		[]string{m.chipStyled(fmt.Sprintf("%d cols", m.draft.NarrowBreakpoint()), m.layoutFocus == layoutFocusSettings && m.layoutSettingIdx == 1)},
		editorW,
		m.layoutFocus == layoutFocusSettings && m.layoutSettingIdx == 1,
	))

	hiddenSet := make(map[string]bool)
	for _, id := range m.effectiveHideSegments() {
		hiddenSet[id] = true
	}
	var hideChips []string
	for idx, modID := range palette {
		lbl := fmt.Sprintf("%s (%s)", moduleDisplayName(tr, loc, modID), modID)
		if hiddenSet[modID] {
			lbl = "✓ " + lbl
		}
		active := hiddenSet[modID] || (m.layoutFocus == layoutFocusSettings && m.layoutSettingIdx == 2 && idx == m.hideSegCursor)
		hideChips = append(hideChips, m.chipStyled(lbl, active))
	}
	lines = append(lines, m.renderFormRow(
		tText(tr, loc, "tui.field.hide_segments", "Narrow Hidden Segments"),
		"layout.narrow.hideSegments",
		hideChips,
		editorW,
		m.layoutFocus == layoutFocusSettings && m.layoutSettingIdx == 2,
	))

	return strings.Join(lines, "\n")
}
