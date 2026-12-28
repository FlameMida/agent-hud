package tui

import (
	"fmt"
	"sort"
	"strings"

	"github.com/FlameMida/agent-hud/internal/domain/config"
)

type layoutFocusArea int

const (
	layoutFocusRows layoutFocusArea = iota
	layoutFocusPalette
	layoutFocusSettings
)

func (m *StudioModel) activeWideRows() []config.RowSpec {
	target := m.readEditTarget()
	if len(target.Layout.Rows) > 0 {
		return target.Layout.Rows
	}
	eff := m.effectiveEditProfile()
	if len(eff.Layout.Rows) > 0 {
		return eff.Layout.Rows
	}
	preset := eff.Preset
	if preset == "" {
		preset = "full"
	}
	if p, err := config.PresetProfile(preset); err == nil {
		return p.Layout.Rows
	}
	return nil
}

func (m *StudioModel) activeMatrixRows() []config.RowSpec {
	if !m.editingNarrowRows {
		return m.activeWideRows()
	}
	target := m.readEditTarget()
	eff := m.effectiveEditProfile()

	// Tier 1: Explicit narrow rows in current edit target or effective merged profile.
	if len(target.Layout.Narrow.Rows) > 0 {
		return target.Layout.Narrow.Rows
	}
	if eff.ProvenanceResolved {
		if eff.ExplicitNarrowRows && len(eff.Layout.Narrow.Rows) > 0 {
			return eff.Layout.Narrow.Rows
		}
	} else if len(eff.Layout.Narrow.Rows) > 0 {
		return eff.Layout.Narrow.Rows
	}

	// Tier 2: Only explicit wide rows configured -> inherit user wide rows (never clobber custom segments).
	if len(target.Layout.Rows) > 0 {
		return target.Layout.Rows
	}
	if eff.ProvenanceResolved {
		if eff.ExplicitWideRows && len(eff.Layout.Rows) > 0 {
			return eff.Layout.Rows
		}
	} else if len(eff.Layout.Rows) > 0 {
		return eff.Layout.Rows
	}

	// Tier 3: Built-in preset narrow rows (without materializing or setting Explicit*).
	preset := eff.Preset
	if preset == "" {
		preset = "full"
	}
	if p, err := config.PresetProfile(preset); err == nil && len(p.Layout.Narrow.Rows) > 0 {
		return p.Layout.Narrow.Rows
	}
	return m.activeWideRows()
}

func (m *StudioModel) ensureEditableMatrix() *[]config.RowSpec {
	var target *config.Profile
	if h := m.activeEditHost(); h != "" {
		target = m.ensureHostOverride(h)
		m.preview.SetHost(h)
	} else {
		target = &m.draft
	}
	if m.editingNarrowRows {
		if len(target.Layout.Narrow.Rows) == 0 {
			src := m.activeMatrixRows()
			cp := make([]config.RowSpec, len(src))
			for i, r := range src {
				cp[i] = config.RowSpec{
					Left:  append([]string(nil), r.Left...),
					Right: append([]string(nil), r.Right...),
				}
			}
			target.Layout.Narrow.Rows = cp
		}
		target.ExplicitNarrowRows = true
		return &target.Layout.Narrow.Rows
	}
	if len(target.Layout.Rows) == 0 {
		src := m.activeWideRows()
		cp := make([]config.RowSpec, len(src))
		for i, r := range src {
			cp[i] = config.RowSpec{
				Left:  append([]string(nil), r.Left...),
				Right: append([]string(nil), r.Right...),
			}
		}
		target.Layout.Rows = cp
	}
	target.ExplicitWideRows = true
	return &target.Layout.Rows
}

// ModulePlacement returns the 0-based row index and side ("L" or "R") if modID (or a mutually
// exclusive quota variant: legacy "quota" vs "quota:primary"/"quota:secondary") is placed
// anywhere in the active matrix.
func (m *StudioModel) ModulePlacement(modID string) (rowIdx int, side string, found bool) {
	rows := m.activeMatrixRows()
	matches := func(id string) bool {
		if id == modID {
			return true
		}
		switch modID {
		case "quota":
			return id == "quota:primary" || id == "quota:secondary"
		case "quota:primary", "quota:secondary":
			return id == "quota"
		}
		return false
	}
	for rIdx, r := range rows {
		for _, id := range r.Left {
			if matches(id) {
				return rIdx, "L", true
			}
		}
		for _, id := range r.Right {
			if matches(id) {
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
	// Validate target bounds BEFORE materializing sparse rows into draft.
	curRows := m.activeMatrixRows()
	if rowIdx < 0 || rowIdx >= len(curRows) {
		return false
	}
	sideLen := len(curRows[rowIdx].Left)
	if isRight {
		sideLen = len(curRows[rowIdx].Right)
	}
	target := localIdx + delta
	if target < 0 || target >= sideLen {
		return false
	}

	rowsPtr := m.ensureEditableMatrix()
	rows := *rowsPtr
	if isRight {
		s := rows[rowIdx].Right
		s[localIdx], s[target] = s[target], s[localIdx]
		rows[rowIdx].Right = s
		m.selectedChip = len(rows[rowIdx].Left) + target
	} else {
		s := rows[rowIdx].Left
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
	// Validate row count BEFORE materializing sparse rows into draft.
	if len(m.activeMatrixRows()) <= 1 {
		return
	}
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

func (m *StudioModel) moveLayoutRow(delta int) bool {
	// Validate row count and target bounds BEFORE materializing sparse rows into draft.
	curRows := m.activeMatrixRows()
	if len(curRows) < 2 {
		return false
	}
	selRow := m.selectedRow
	if selRow < 0 || selRow >= len(curRows) {
		selRow = 0
	}
	target := selRow + delta
	if target < 0 || target >= len(curRows) {
		return false
	}

	rowsPtr := m.ensureEditableMatrix()
	rows := *rowsPtr
	m.selectedRow = selRow
	rows[m.selectedRow], rows[target] = rows[target], rows[m.selectedRow]
	*rowsPtr = rows
	m.selectedRow = target
	m.recomputeDirty()
	return true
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
	m.mutateEditTarget(func(p *config.Profile) {
		p.Layout.Narrow.HideSegments = next
		p.ExplicitHideSegments = true
	})
}

func (m *StudioModel) effectiveHideSegments() []string {
	target := m.readEditTarget()
	if target.Layout.Narrow.HideSegments != nil {
		return target.Layout.Narrow.HideSegments
	}
	eff := m.effectiveEditProfile()
	if eff.Layout.Narrow.HideSegments != nil {
		return eff.Layout.Narrow.HideSegments
	}
	preset := eff.Preset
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
	case "J", "shift+down":
		m.moveLayoutRow(1)
		return true
	case "K", "shift+up":
		m.moveLayoutRow(-1)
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
		return m.handleLayoutSettingsKey(key)
	}
	return false
}

type layoutSettingKind int

const (
	layoutSettingInt layoutSettingKind = iota
	layoutSettingEnum
	layoutSettingHideSegments
)

type layoutSettingField struct {
	id           string
	labelKey     string
	fallback     string
	prop         string
	kind         layoutSettingKind
	min          int
	max          int
	step         int
	unitKey      string
	unitFallback string
	options      []string
	optKeyPrefix string
	isExplicit   func(target config.Profile) bool
	effInt       func(eff config.Profile) int
	setInt       func(p *config.Profile, v int)
	effEnum      func(eff config.Profile) string
	setEnum      func(p *config.Profile, v string)
	reset        func(p *config.Profile)
}

func intPtr(v int) *int { return &v }

var layoutSettingFields = []layoutSettingField{
	{
		id:         "paddingLeft",
		labelKey:   "tui.field.padding_left",
		fallback:   "Left Padding",
		prop:       "layout.paddingLeft",
		kind:       layoutSettingInt,
		min:        0,
		max:        20,
		step:       1,
		isExplicit: func(t config.Profile) bool { return t.Layout.PaddingLeft != nil },
		effInt:     func(e config.Profile) int { return e.EffectivePaddingLeft() },
		setInt:     func(p *config.Profile, v int) { p.Layout.PaddingLeft = intPtr(v) },
		reset:      func(p *config.Profile) { p.Layout.PaddingLeft = nil },
	},
	{
		id:         "paddingRight",
		labelKey:   "tui.field.padding_right",
		fallback:   "Right Padding",
		prop:       "layout.paddingRight",
		kind:       layoutSettingInt,
		min:        0,
		max:        20,
		step:       1,
		isExplicit: func(t config.Profile) bool { return t.Layout.PaddingRight != nil },
		effInt:     func(e config.Profile) int { return e.EffectivePaddingRight() },
		setInt:     func(p *config.Profile, v int) { p.Layout.PaddingRight = intPtr(v) },
		reset:      func(p *config.Profile) { p.Layout.PaddingRight = nil },
	},
	{
		id:         "paddingTop",
		labelKey:   "tui.field.padding_top",
		fallback:   "Top Blank Lines",
		prop:       "layout.paddingTop",
		kind:       layoutSettingInt,
		min:        0,
		max:        4,
		step:       1,
		isExplicit: func(t config.Profile) bool { return t.Layout.PaddingTop != nil },
		effInt:     func(e config.Profile) int { return e.EffectivePaddingTop() },
		setInt:     func(p *config.Profile, v int) { p.Layout.PaddingTop = intPtr(v) },
		reset:      func(p *config.Profile) { p.Layout.PaddingTop = nil },
	},
	{
		id:         "rowGap",
		labelKey:   "tui.field.row_gap",
		fallback:   "Row Gap",
		prop:       "layout.rowGap",
		kind:       layoutSettingInt,
		min:        0,
		max:        2,
		step:       1,
		isExplicit: func(t config.Profile) bool { return t.Layout.RowGap != nil },
		effInt:     func(e config.Profile) int { return e.EffectiveRowGap() },
		setInt:     func(p *config.Profile, v int) { p.Layout.RowGap = intPtr(v) },
		reset:      func(p *config.Profile) { p.Layout.RowGap = nil },
	},
	{
		id:           "alignMode",
		labelKey:     "tui.field.align_mode",
		fallback:     "Alignment Mode",
		prop:         "layout.alignMode",
		kind:         layoutSettingEnum,
		options:      AlignModeOptions,
		optKeyPrefix: "tui.opt.align.",
		isExplicit:   func(t config.Profile) bool { return t.Layout.AlignMode != "" },
		effEnum:      func(e config.Profile) string { return e.EffectiveAlignMode() },
		setEnum:      func(p *config.Profile, v string) { p.Layout.AlignMode = v },
		reset:        func(p *config.Profile) { p.Layout.AlignMode = "" },
	},
	{
		id:         "minGap",
		labelKey:   "tui.field.min_gap",
		fallback:   "Min Left/Right Gap",
		prop:       "layout.minGap",
		kind:       layoutSettingInt,
		min:        1,
		max:        16,
		step:       1,
		isExplicit: func(t config.Profile) bool { return t.Layout.MinGap != nil },
		effInt:     func(e config.Profile) int { return e.EffectiveMinGap() },
		setInt:     func(p *config.Profile, v int) { p.Layout.MinGap = intPtr(v) },
		reset:      func(p *config.Profile) { p.Layout.MinGap = nil },
	},
	{
		id:           "path.style",
		labelKey:     "tui.field.path_style",
		fallback:     "Project Path Style",
		prop:         "layout.path.style",
		kind:         layoutSettingEnum,
		options:      PathStyleOptions,
		optKeyPrefix: "tui.opt.path.",
		isExplicit:   func(t config.Profile) bool { return t.Layout.Path.Style != "" },
		effEnum:      func(e config.Profile) string { return e.EffectivePathStyle() },
		setEnum:      func(p *config.Profile, v string) { p.Layout.Path.Style = v },
		reset:        func(p *config.Profile) { p.Layout.Path.Style = "" },
	},
	{
		id:         "path.depth",
		labelKey:   "tui.field.path_depth",
		fallback:   "Path Depth",
		prop:       "layout.path.depth",
		kind:       layoutSettingInt,
		min:        1,
		max:        10,
		step:       1,
		isExplicit: func(t config.Profile) bool { return t.Layout.Path.Depth != nil },
		effInt:     func(e config.Profile) int { return e.EffectivePathDepth() },
		setInt:     func(p *config.Profile, v int) { p.Layout.Path.Depth = intPtr(v) },
		reset:      func(p *config.Profile) { p.Layout.Path.Depth = nil },
	},
	{
		id:         "path.maxLength",
		labelKey:   "tui.field.path_max_length",
		fallback:   "Path Max Length",
		prop:       "layout.path.maxLength",
		kind:       layoutSettingInt,
		min:        8,
		max:        120,
		step:       4,
		isExplicit: func(t config.Profile) bool { return t.Layout.Path.MaxLength != nil },
		effInt:     func(e config.Profile) int { return e.EffectivePathMaxLength() },
		setInt:     func(p *config.Profile, v int) { p.Layout.Path.MaxLength = intPtr(v) },
		reset:      func(p *config.Profile) { p.Layout.Path.MaxLength = nil },
	},
	{
		id:         "horizontalPadding",
		labelKey:   "tui.field.horizontal_padding",
		fallback:   "Horizontal Padding",
		prop:       "layout.horizontalPadding",
		kind:       layoutSettingInt,
		min:        0,
		max:        20,
		step:       1,
		isExplicit: func(t config.Profile) bool { return t.Layout.HorizontalPadding > 0 },
		effInt:     func(e config.Profile) int { return e.Layout.HorizontalPadding },
		setInt:     func(p *config.Profile, v int) { p.Layout.HorizontalPadding = v },
		reset:      func(p *config.Profile) { p.Layout.HorizontalPadding = 0 },
	},
	{
		id:           "narrow.breakpoint",
		labelKey:     "tui.field.narrow_breakpoint",
		fallback:     "Narrow Breakpoint",
		prop:         "layout.narrow.breakpoint",
		kind:         layoutSettingInt,
		min:          40,
		max:          300,
		step:         5,
		unitKey:      "tui.layout.cols_unit",
		unitFallback: "cols",
		isExplicit:   func(t config.Profile) bool { return t.Layout.Narrow.Breakpoint > 0 },
		effInt:       func(e config.Profile) int { return e.NarrowBreakpoint() },
		setInt:       func(p *config.Profile, v int) { p.Layout.Narrow.Breakpoint = v },
		reset:        func(p *config.Profile) { p.Layout.Narrow.Breakpoint = 0 },
	},
	{
		id:         "hideSegments",
		labelKey:   "tui.field.hide_segments",
		fallback:   "Narrow Hidden Segments",
		prop:       "layout.narrow.hideSegments",
		kind:       layoutSettingHideSegments,
		isExplicit: func(t config.Profile) bool { return t.Layout.Narrow.HideSegments != nil },
		reset: func(p *config.Profile) {
			p.Layout.Narrow.HideSegments = nil
			p.ExplicitHideSegments = false
		},
	},
}

func (m *StudioModel) handleLayoutSettingsKey(key string) bool {
	if m.layoutSettingIdx < 0 {
		m.layoutSettingIdx = 0
	}
	if m.layoutSettingIdx >= len(layoutSettingFields) {
		m.layoutSettingIdx = len(layoutSettingFields) - 1
	}
	field := layoutSettingFields[m.layoutSettingIdx]

	switch key {
	case "up", "k":
		if m.layoutSettingIdx > 0 {
			m.layoutSettingIdx--
		}
		return true
	case "down", "j":
		if m.layoutSettingIdx+1 < len(layoutSettingFields) {
			m.layoutSettingIdx++
		}
		return true
	case "backspace", "u":
		// Scoped single-field reset to inherit (deletes ONLY this field from current edit layer).
		if field.reset != nil {
			m.mutateEditTarget(func(p *config.Profile) {
				field.reset(p)
			})
			return true
		}
		return false
	case "left":
		switch field.kind {
		case layoutSettingInt:
			cur := field.effInt(m.effectiveEditProfile())
			next := cur - field.step
			if next < field.min {
				next = field.min
			}
			if next != cur || !field.isExplicit(m.readEditTarget()) {
				m.mutateEditTarget(func(p *config.Profile) { field.setInt(p, next) })
			}
			return true
		case layoutSettingEnum:
			cur := field.effEnum(m.effectiveEditProfile())
			next := cycleOption(field.options, cur, -1)
			m.mutateEditTarget(func(p *config.Profile) { field.setEnum(p, next) })
			return true
		case layoutSettingHideSegments:
			if m.hideSegCursor > 0 {
				m.hideSegCursor--
			}
			return true
		}
	case "right", "l":
		switch field.kind {
		case layoutSettingInt:
			cur := field.effInt(m.effectiveEditProfile())
			next := cur + field.step
			if next > field.max {
				next = field.max
			}
			if next != cur || !field.isExplicit(m.readEditTarget()) {
				m.mutateEditTarget(func(p *config.Profile) { field.setInt(p, next) })
			}
			return true
		case layoutSettingEnum:
			cur := field.effEnum(m.effectiveEditProfile())
			next := cycleOption(field.options, cur, 1)
			m.mutateEditTarget(func(p *config.Profile) { field.setEnum(p, next) })
			return true
		case layoutSettingHideSegments:
			mods := m.AllPaletteModules()
			if m.hideSegCursor+1 < len(mods) {
				m.hideSegCursor++
			}
			return true
		}
	case "enter", " ", "space":
		switch field.kind {
		case layoutSettingEnum:
			cur := field.effEnum(m.effectiveEditProfile())
			next := cycleOption(field.options, cur, 1)
			m.mutateEditTarget(func(p *config.Profile) { field.setEnum(p, next) })
			return true
		case layoutSettingHideSegments:
			mods := m.AllPaletteModules()
			if m.hideSegCursor >= 0 && m.hideSegCursor < len(mods) {
				m.toggleHideSegment(mods[m.hideSegCursor])
			}
			return true
		}
	}
	return false
}

func (m *StudioModel) renderLayoutSection(editorW int) string {
	tr := m.deps.Translator
	loc := m.locale

	targetProp := m.propPath("layout.rows")
	targetLabel := tText(tr, loc, "tui.layout.target_wide", "Wide Rows")
	if m.editingNarrowRows {
		targetProp = m.propPath("layout.narrow.rows")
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
	barW := editorW
	if barW < 1 {
		barW = 1
	}
	actionText := selSummary + "\n" + tText(tr, loc, "tui.layout.action_bar", "Actions: [←/→] Select  [[]/[]] Reorder  [r] Flip L/R  [x/Del] Remove  [J/K] Move Row  [+/-] Row  [m] Wide/Narrow")
	if barW <= m.styles.ActionBar.GetHorizontalFrameSize() {
		lines = append(lines, clipLineVisible(selSummary, barW))
	} else {
		lines = append(lines, m.styles.ActionBar.Width(barW).Render(actionText))
	}

	// Row cards with clean button-free module chips (localized name + ID only) + exact JSONC row path caption.
	rows := m.activeMatrixRows()
	leftLbl := tText(tr, loc, "tui.layout.left", "Left")
	rightLbl := tText(tr, loc, "tui.layout.right", "Right")
	rowLbl := tText(tr, loc, "tui.layout.row_label", "Row")
	emptyLbl := tText(tr, loc, "tui.layout.empty", "(empty)")
	chipInnerW := barW - m.styles.RowCard.GetHorizontalFrameSize() - 10
	if chipInnerW < 1 {
		chipInnerW = 1
	}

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

		leftStr := m.styles.Muted.Render(emptyLbl)
		if len(leftChips) > 0 {
			leftStr = wrapChips(leftChips, chipInnerW)
		}
		rightStr := m.styles.Muted.Render(emptyLbl)
		if len(rightChips) > 0 {
			rightStr = wrapChips(rightChips, chipInnerW)
		}

		rowProp := fmt.Sprintf("%s[%d]", targetProp, rIdx)
		body := fmt.Sprintf("%s  %s\n  %s: %s\n  %s: %s",
			m.styles.FieldLabel.Render(fmt.Sprintf("%s %d", rowLbl, rIdx+1)),
			m.styles.FieldProp.Render(rowProp),
			m.styles.Muted.Render(leftLbl), leftStr,
			m.styles.Muted.Render(rightLbl), rightStr,
		)
		if barW <= m.styles.RowCard.GetHorizontalFrameSize() {
			lines = append(lines, clipLineVisible(fmt.Sprintf("%s %d", rowLbl, rIdx+1), barW))
		} else if rIdx == m.selectedRow {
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
	palInnerW := barW - m.styles.PaletteBox.GetHorizontalFrameSize()
	if palInnerW < 1 {
		palInnerW = 1
	}
	palContent := m.styles.FieldLabel.Render(tText(tr, loc, "tui.layout.palette_title", "Available Module Palette")) +
		"\n" + wrapChips(palChips, palInnerW)
	if barW <= m.styles.PaletteBox.GetHorizontalFrameSize() {
		lines = append(lines, clipLineVisible(tText(tr, loc, "tui.layout.palette_title", "Palette"), barW))
	} else {
		lines = append(lines, m.styles.PaletteBox.Width(barW).Render(palContent))
	}

	// Declarative layout, spacing, alignment, path, and narrow settings with scoped inherit reset.
	effLayout := m.effectiveEditProfile()
	rawTarget := m.readEditTarget()
	inheritLbl := tText(tr, loc, "tui.opt.inherit", "Inherit Global")
	resetHint := tText(tr, loc, "tui.opt.reset_inherit", "[Backspace/u] Inherit")

	for idx, field := range layoutSettingFields {
		focused := m.layoutFocus == layoutFocusSettings && m.layoutSettingIdx == idx
		label := tText(tr, loc, field.labelKey, field.fallback)
		prop := m.propPath(field.prop)
		explicit := field.isExplicit != nil && field.isExplicit(rawTarget)

		var chips []string
		switch field.kind {
		case layoutSettingInt:
			val := field.effInt(effLayout)
			valText := fmt.Sprintf("%d", val)
			if field.unitKey != "" {
				valText = fmt.Sprintf("%d %s", val, tText(tr, loc, field.unitKey, field.unitFallback))
			}
			if !explicit {
				valText += " (" + inheritLbl + ")"
			}
			chips = append(chips, m.chipStyled(valText, focused))
			if focused {
				chips = append(chips, m.chipStyled(resetHint, false))
			}
		case layoutSettingEnum:
			cur := field.effEnum(effLayout)
			for _, opt := range field.options {
				optLbl := tText(tr, loc, field.optKeyPrefix+opt, opt)
				chips = append(chips, m.chipStyled(optLbl, cur == opt))
			}
			if !explicit {
				chips = append(chips, m.chipStyled(inheritLbl, false))
			} else if focused {
				chips = append(chips, m.chipStyled(resetHint, false))
			}
		case layoutSettingHideSegments:
			hiddenSet := make(map[string]bool)
			for _, id := range m.effectiveHideSegments() {
				hiddenSet[id] = true
			}
			for mIdx, modID := range palette {
				lbl := fmt.Sprintf("%s (%s)", moduleDisplayName(tr, loc, modID), modID)
				if hiddenSet[modID] {
					lbl = "✓ " + lbl
				}
				active := hiddenSet[modID] || (focused && mIdx == m.hideSegCursor)
				chips = append(chips, m.chipStyled(lbl, active))
			}
			if focused {
				chips = append(chips, m.chipStyled(resetHint, false))
			}
		}

		lines = append(lines, m.renderFormRow(label, prop, chips, editorW, focused))
	}

	return strings.Join(lines, "\n")
}
