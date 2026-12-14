package layout

import (
	"strings"

	"github.com/FlameMida/agent-hud/internal/domain/config"
	"github.com/FlameMida/agent-hud/internal/domain/hud"
)

// Builder constructs an emitter-agnostic LayoutIR from CanonicalState and Profile.
type Builder struct {
	tr Translator
}

// NewBuilder constructs a layout Builder with an optional Translator.
func NewBuilder(tr Translator) *Builder {
	return &Builder{tr: tr}
}

// Build lays out segments into rows according to profile and terminal width budget.
// - widthBudget < 0: returns an empty LayoutIR with HostWidth == widthBudget (unusable width sentinel).
// - widthBudget == 0: unbounded horizontal layout (no width degradation).
// - widthBudget > 0: applies deterministic margin shrink and 5-level single-line degradation (zero splitting).
func (b *Builder) Build(state hud.CanonicalState, profile config.Profile, widthBudget int) LayoutIR {
	if widthBudget < 0 {
		return LayoutIR{
			HostWidth: widthBudget,
			NoColor:   state.NoColor,
		}
	}

	effProfile := config.ResolveForHost(profile, state.HostID)
	theme := effProfile.EffectiveTheme()
	thresholds := effProfile.EffectiveThresholds()
	ascii := strings.EqualFold(theme.Icons, "ascii")

	rawSep := theme.Separator
	if rawSep == "" {
		if ascii {
			rawSep = " | "
		} else {
			rawSep = " │ "
		}
	}
	sep := SanitizeSeparator(rawSep)
	ellipsis := "…"
	if ascii {
		ellipsis = "."
	}

	padL := effProfile.EffectivePaddingLeft()
	padR := effProfile.EffectivePaddingRight()
	padT := effProfile.EffectivePaddingTop()
	rowGap := effProfile.EffectiveRowGap()
	alignMode := effProfile.EffectiveAlignMode()
	minGap := effProfile.EffectiveMinGap()

	hostWidth := widthBudget
	contentWidth := 0
	if hostWidth > 0 {
		padL, padR = shrinkMarginsDeterministic(hostWidth, padL, padR)
		contentWidth = hostWidth - padL - padR
	}

	narrow := effProfile.IsNarrow(hostWidth)
	effectivePathMaxLen := effProfile.EffectivePathMaxLength()
	if narrow && effectivePathMaxLen > 16 {
		effectivePathMaxLen = 16
	}

	baseRC := renderCtx{
		state:               state,
		profile:             effProfile,
		theme:               theme,
		thresholds:          thresholds,
		sep:                 sep,
		narrow:              narrow,
		ascii:               ascii,
		effectivePathMaxLen: effectivePathMaxLen,
		tr:                  b.tr,
	}

	rowSpecs := effProfile.EffectiveRows(state.HostID, hostWidth)
	var rows []RowNode
	for _, rs := range rowSpecs {
		row, ok := buildSingleRow(rs, baseRC, contentWidth, alignMode, minGap, ellipsis)
		if !ok {
			continue
		}
		rows = append(rows, row)
	}

	hostVersion := ""
	if state.Session != nil {
		hostVersion = strings.TrimSpace(state.Session.HostVersion)
	}

	return LayoutIR{
		Rows:         rows,
		Separator:    sep,
		HostVersion:  hostVersion,
		HostWidth:    hostWidth,
		ContentWidth: contentWidth,
		PaddingLeft:  padL,
		PaddingRight: padR,
		PaddingTop:   padT,
		RowGap:       rowGap,
		AlignMode:    alignMode,
		MinGap:       minGap,
		NoColor:      state.NoColor,
	}
}

// shrinkMarginsDeterministic enforces padL=padR=0 for hostWidth <= 20, and for hostWidth > 20
// decrements the larger side by 1 (decrementing padR first on ties so odd remainder stays in padL)
// until ContentWidth = hostWidth - padL - padR >= 20.
func shrinkMarginsDeterministic(hostWidth, padL, padR int) (int, int) {
	if padL < 0 {
		padL = 0
	}
	if padR < 0 {
		padR = 0
	}
	if hostWidth <= 20 {
		return 0, 0
	}
	maxTotalPad := hostWidth - 20
	for padL+padR > maxTotalPad {
		if padL > padR {
			padL--
		} else {
			padR--
		}
	}
	return padL, padR
}

var (
	l5aDropOrder = []string{
		"session", "environment", "memory", "custom:*",
		"mcp", "tasks", "agents", "duration", "tokens", "cache",
	}
	l5cDropOrder = []string{
		"speed", "git", "project", "tools", "quota", "cost",
	}
)

func buildSingleRow(rs config.RowSpec, baseRC renderCtx, contentWidth int, alignMode string, minGap int, ellipsis string) (RowNode, bool) {
	ds := degradeState{
		rowMinGap: minGap,
	}
	if baseRC.narrow {
		ds.gitCompact = true
		ds.compactBars = true
		ds.stripDetails = true
	}

	leftIDs := append([]string(nil), rs.Left...)
	rightIDs := append([]string(nil), rs.Right...)

	renderWith := func(state degradeState) ([]SegmentNode, []SegmentNode) {
		rc := baseRC
		rc.degrade = state
		return renderSegmentList(leftIDs, rc), renderSegmentList(rightIDs, rc)
	}

	leftSegs, rightSegs := renderWith(ds)
	if len(leftSegs) == 0 && len(rightSegs) == 0 {
		return RowNode{}, false
	}
	if contentWidth <= 0 {
		return RowNode{Left: leftSegs, Right: rightSegs, MinGap: ds.rowMinGap}, true
	}

	sep := baseRC.sep
	fits := func() bool {
		return rowEffectiveWidth(leftSegs, rightSegs, sep, alignMode, ds.rowMinGap) <= contentWidth
	}
	if fits() {
		return RowNode{Left: leftSegs, Right: rightSegs, MinGap: ds.rowMinGap}, true
	}

	// Helper for L1 dynamic path compression (with 8-col floor and L2 git escalation guard).
	runL1 := func() (done bool) {
		projSeg, hasProj := findSegmentNode(leftSegs, rightSegs, "project")
		if !hasProj || len(projSeg.Spans) == 0 {
			return false
		}
		naturalPathW := SpanVisibleWidth(projSeg.Spans[0])
		rowW := rowEffectiveWidth(leftSegs, rightSegs, sep, alignMode, ds.rowMinGap)
		siblingW := rowW - naturalPathW
		availPathCols := contentWidth - siblingW

		// Natural path already fits within availPathCols (e.g. "MDM"=3) -> shouldn't touch git if row fits.
		if naturalPathW <= availPathCols && fits() {
			return true
		}

		hasUncompactedGit := !ds.gitCompact && hasSegmentNode(leftSegs, rightSegs, "git")
		// L1 floor: never pass < 8 cols to FormatSmartPath.
		floorBudget := availPathCols
		if floorBudget < 8 {
			floorBudget = 8
		}
		if floorBudget > baseRC.effectivePathMaxLen {
			floorBudget = baseRC.effectivePathMaxLen
		}
		ds.pathBudget = floorBudget
		leftSegs, rightSegs = renderWith(ds)

		// L1 escalation exception: if availPathCols < 8 and natural path exceeded availPathCols
		// while row still has uncompacted git, escalate to L2 instead of crushing the path first.
		if availPathCols < 8 && naturalPathW > availPathCols && hasUncompactedGit {
			return false
		}
		return fits()
	}

	// L1: Dynamic path compression.
	if runL1() {
		return RowNode{Left: leftSegs, Right: rightSegs, MinGap: ds.rowMinGap}, true
	}

	// L2: Git compact (without prematurely shrinking bars or stripping details), then re-run L1 once.
	if !ds.gitCompact && hasSegmentNode(leftSegs, rightSegs, "git") {
		ds.gitCompact = true
		ds.pathBudget = 0
		leftSegs, rightSegs = renderWith(ds)
		if fits() {
			return RowNode{Left: leftSegs, Right: rightSegs, MinGap: ds.rowMinGap}, true
		}
		if runL1() {
			return RowNode{Left: leftSegs, Right: rightSegs, MinGap: ds.rowMinGap}, true
		}
	}

	// L3: Monotonic bar shrink (min(wide, narrow)) + secondary quota percent-only.
	if !ds.compactBars {
		ds.compactBars = true
		leftSegs, rightSegs = renderWith(ds)
		if fits() {
			return RowNode{Left: leftSegs, Right: rightSegs, MinGap: ds.rowMinGap}, true
		}
	}

	// L4: Strip secondary parentheticals/suffixes (incl. (+N)), then re-run L1 once.
	if !ds.stripDetails {
		ds.stripDetails = true
		ds.pathBudget = 0
		leftSegs, rightSegs = renderWith(ds)
		if fits() {
			return RowNode{Left: leftSegs, Right: rightSegs, MinGap: ds.rowMinGap}, true
		}
		if runL1() {
			return RowNode{Left: leftSegs, Right: rightSegs, MinGap: ds.rowMinGap}, true
		}
	}

	// L5a: Low-priority segment drop (first fit stops immediately).
	for _, target := range l5aDropOrder {
		if target == "custom:*" {
			for removeOneCustomSegment(&leftIDs, &rightIDs, &leftSegs, &rightSegs) {
				if fits() {
					return RowNode{Left: leftSegs, Right: rightSegs, MinGap: ds.rowMinGap}, true
				}
			}
			continue
		}
		if removeSegmentByID(&leftIDs, &rightIDs, &leftSegs, &rightSegs, target) {
			if fits() {
				return RowNode{Left: leftSegs, Right: rightSegs, MinGap: ds.rowMinGap}, true
			}
		}
	}

	// L5b: Row2 right-anchor speed protection when both quota and speed are present.
	if hasSegmentNode(leftSegs, rightSegs, "speed") && hasSegmentNode(leftSegs, rightSegs, "quota") && !fits() {
		if !ds.quotaPrimaryPercentOnly {
			ds.quotaPrimaryPercentOnly = true
			leftSegs, rightSegs = renderWith(ds)
			if fits() {
				return RowNode{Left: leftSegs, Right: rightSegs, MinGap: ds.rowMinGap}, true
			}
		}
		if alignMode == "between" && len(leftSegs) > 0 && len(rightSegs) > 0 && ds.rowMinGap > 1 {
			ds.rowMinGap = 1
			if fits() {
				return RowNode{Left: leftSegs, Right: rightSegs, MinGap: ds.rowMinGap}, true
			}
		}
	}

	// L5c: Remaining non-core drop, then rowMinGap step-down, then core segment feasible allocation.
	for _, target := range l5cDropOrder {
		if removeSegmentByID(&leftIDs, &rightIDs, &leftSegs, &rightSegs, target) {
			if fits() {
				return RowNode{Left: leftSegs, Right: rightSegs, MinGap: ds.rowMinGap}, true
			}
		}
	}
	if alignMode == "between" && len(leftSegs) > 0 && len(rightSegs) > 0 && ds.rowMinGap > 1 {
		ds.rowMinGap = 1
		if fits() {
			return RowNode{Left: leftSegs, Right: rightSegs, MinGap: ds.rowMinGap}, true
		}
	}

	// Try stripping context bar to percent-only before eliminating core segments.
	if !ds.contextPercentOnly && hasSegmentNode(leftSegs, rightSegs, "context") && !fits() {
		ds.contextPercentOnly = true
		leftSegs, rightSegs = renderWith(ds)
		if fits() {
			return RowNode{Left: leftSegs, Right: rightSegs, MinGap: ds.rowMinGap}, true
		}
	}

	// Core segment feasible elimination & budget allocation.
	leftSegs, rightSegs = allocateCoreRow(leftSegs, rightSegs, contentWidth, sep, alignMode, ds.rowMinGap, ellipsis)
	if len(leftSegs) == 0 && len(rightSegs) == 0 {
		return RowNode{}, false
	}

	// Final whole-line plain-text re-measure guard (catches any cross-segment grapheme inflation).
	leftSegs, rightSegs = enforceWholeLineWidthGuard(leftSegs, rightSegs, contentWidth, sep, alignMode, ds.rowMinGap, ellipsis)
	if len(leftSegs) == 0 && len(rightSegs) == 0 {
		return RowNode{}, false
	}
	return RowNode{Left: leftSegs, Right: rightSegs, MinGap: ds.rowMinGap}, true
}

func coreMinWidth(id string) int {
	switch id {
	case "context":
		return 4
	case "model":
		return 4
	case "status":
		return 3
	default:
		return 3
	}
}

func allocateCoreRow(left, right []SegmentNode, contentWidth int, sep, alignMode string, rowMinGap int, ellipsis string) ([]SegmentNode, []SegmentNode) {
	totalSegs := func() int { return len(left) + len(right) }
	sumMinW := func() int {
		sum := 0
		for _, s := range left {
			sum += min(segmentVisibleWidth(s), coreMinWidth(s.ID))
		}
		for _, s := range right {
			sum += min(segmentVisibleWidth(s), coreMinWidth(s.ID))
		}
		return sum
	}
	dropLowestCore := func() bool {
		// 1. Any non-{status,model,context} segment first (from right, then left).
		for i := len(right) - 1; i >= 0; i-- {
			if right[i].ID != "status" && right[i].ID != "model" && right[i].ID != "context" {
				right = append(right[:i], right[i+1:]...)
				return true
			}
		}
		for i := len(left) - 1; i >= 0; i-- {
			if left[i].ID != "status" && left[i].ID != "model" && left[i].ID != "context" {
				left = append(left[:i], left[i+1:]...)
				return true
			}
		}
		// 2. Core elimination order: status -> model -> context survives last.
		for _, id := range []string{"status", "model"} {
			if removeSegNode(&left, &right, id) {
				return true
			}
		}
		// Fallback: drop last segment if duplicates exist.
		if len(right) > 0 {
			right = right[:len(right)-1]
			return true
		}
		if len(left) > 1 {
			left = left[:len(left)-1]
			return true
		}
		return false
	}

	for totalSegs() > 1 {
		overhead := rowOverhead(len(left), len(right), sep, alignMode, rowMinGap)
		if sumMinW()+overhead <= contentWidth {
			break
		}
		if !dropLowestCore() {
			break
		}
		if rowEffectiveWidth(left, right, sep, alignMode, rowMinGap) <= contentWidth {
			return left, right
		}
	}

	if totalSegs() == 0 {
		return nil, nil
	}
	if totalSegs() == 1 {
		if len(left) == 1 {
			left[0] = truncateSegmentToBudget(left[0], contentWidth, ellipsis)
		} else {
			right[0] = truncateSegmentToBudget(right[0], contentWidth, ellipsis)
		}
		return left, right
	}

	overhead := rowOverhead(len(left), len(right), sep, alignMode, rowMinGap)
	avail := contentWidth - overhead
	if avail < totalSegs() {
		avail = totalSegs()
	}

	type segRef struct {
		isRight bool
		idx     int
		id      string
		curW    int
		minW    int
		alloc   int
	}
	refs := make([]segRef, 0, totalSegs())
	for i, s := range left {
		w := segmentVisibleWidth(s)
		mw := min(w, coreMinWidth(s.ID))
		refs = append(refs, segRef{isRight: false, idx: i, id: s.ID, curW: w, minW: mw, alloc: mw})
	}
	for i, s := range right {
		w := segmentVisibleWidth(s)
		mw := min(w, coreMinWidth(s.ID))
		refs = append(refs, segRef{isRight: true, idx: i, id: s.ID, curW: w, minW: mw, alloc: mw})
	}

	used := 0
	for _, r := range refs {
		used += r.alloc
	}
	rem := avail - used

	// Priority pass 1: context (capped at max(minW, avail/3)) -> model -> status -> others.
	give := func(matchID string, capFn func(segRef) int) {
		for i := range refs {
			if rem <= 0 {
				return
			}
			if matchID != "" && refs[i].id != matchID {
				continue
			}
			target := refs[i].curW
			if capFn != nil {
				target = min(target, capFn(refs[i]))
			}
			if target > refs[i].alloc {
				add := min(rem, target-refs[i].alloc)
				refs[i].alloc += add
				rem -= add
			}
		}
	}
	give("context", func(r segRef) int { return max(r.minW, avail/3) })
	give("model", nil)
	give("status", nil)
	give("", nil)

	// Priority pass 2: redistribute any remaining surplus so context can also grow if others fit.
	if rem > 0 {
		give("context", nil)
	}

	for _, r := range refs {
		if r.curW > r.alloc {
			if r.isRight {
				right[r.idx] = truncateSegmentToBudget(right[r.idx], r.alloc, ellipsis)
			} else {
				left[r.idx] = truncateSegmentToBudget(left[r.idx], r.alloc, ellipsis)
			}
		}
	}
	return left, right
}

func enforceWholeLineWidthGuard(left, right []SegmentNode, contentWidth int, sep, alignMode string, rowMinGap int, ellipsis string) ([]SegmentNode, []SegmentNode) {
	for iter := 0; iter < 64; iter++ {
		w := rowEffectiveWidth(left, right, sep, alignMode, rowMinGap)
		if w <= contentWidth {
			return left, right
		}
		excess := w - contentWidth
		// Trim the last segment first.
		var target *SegmentNode
		if len(right) > 0 {
			target = &right[len(right)-1]
		} else if len(left) > 0 {
			target = &left[len(left)-1]
		} else {
			return nil, nil
		}
		segW := segmentVisibleWidth(*target)
		newBudget := segW - excess
		if newBudget <= 0 {
			if len(right) > 1 || (len(right) == 1 && len(left) > 0) {
				right = right[:len(right)-1]
			} else if len(left) > 1 {
				left = left[:len(left)-1]
			} else if len(right) == 1 {
				// Last surviving right-only segment at tiny contentWidth: hard truncate plain text to contentWidth.
				right[0] = truncateSegmentToBudget(right[0], contentWidth, ellipsis)
				return left, right
			} else {
				// Last surviving segment at tiny contentWidth: hard truncate plain text to contentWidth.
				left[0] = truncateSegmentToBudget(left[0], contentWidth, ellipsis)
				return left, right
			}
			continue
		}
		*target = truncateSegmentToBudget(*target, newBudget, ellipsis)
	}
	return left, right
}

func truncateSegmentToBudget(seg SegmentNode, maxCols int, ellipsis string) SegmentNode {
	if maxCols <= 0 {
		return SegmentNode{ID: seg.ID}
	}
	if segmentVisibleWidth(seg) <= maxCols && MeasureVisibleWidth(rowPlainText([]SegmentNode{seg}, nil, "", "flow", 0)) <= maxCols {
		return seg
	}
	if len(seg.Spans) == 1 {
		sp := TruncateSpanToWidth(seg.Spans[0], maxCols, ellipsis)
		if sp.Text == "" {
			return SegmentNode{ID: seg.ID}
		}
		return SegmentNode{ID: seg.ID, Spans: []Span{sp}}
	}

	var out []Span
	rem := maxCols
	for _, sp := range seg.Spans {
		if rem <= 0 {
			break
		}
		spW := SpanVisibleWidth(sp)
		if spW <= rem {
			out = append(out, sp)
			rem -= spW
			continue
		}
		tr := TruncateSpanToWidth(sp, rem, ellipsis)
		if tr.Text != "" {
			out = append(out, tr)
		}
		break
	}
	if len(out) == 0 && len(seg.Spans) > 0 {
		tr := TruncateSpanToWidth(seg.Spans[0], maxCols, ellipsis)
		if tr.Text != "" {
			out = append(out, tr)
		}
	}
	res := SegmentNode{ID: seg.ID, Spans: out}
	if MeasureVisibleWidth(rowPlainText([]SegmentNode{res}, nil, "", "flow", 0)) > maxCols {
		var sb strings.Builder
		for _, sp := range seg.Spans {
			sb.WriteString(sp.Text)
		}
		role := RoleDefault
		if len(seg.Spans) > 0 {
			role = seg.Spans[0].Role
		}
		res = SegmentNode{
			ID: seg.ID,
			Spans: []Span{{
				Kind: SpanText,
				Text: TruncateVisible(sb.String(), maxCols, ellipsis),
				Role: role,
			}},
		}
	}
	return res
}

// ApplyVerticalBudget enforces the universally feasible vertical height budget across all
// (heightBudget, bodyRows, PaddingTop, RowGap, Notice, hasVisibleExtensionStatus) combinations,
// mathematically guaranteeing resultHUDLines + extRows <= targetMax with zero panics.
func ApplyVerticalBudget(ir *LayoutIR, heightBudget, hostReservedLines int, hasVisibleExtensionStatus bool) {
	if ir == nil {
		return
	}
	bodyRows := len(ir.Rows)
	hasNotice := strings.TrimSpace(SanitizeText(ir.Notice)) != ""
	noticeRows := 0
	if hasNotice {
		noticeRows = 1
	}
	extRows := 0
	if hasVisibleExtensionStatus {
		extRows = 1
	}

	// Pre-zero top/row gap when there are no body rows (runs BEFORE hasLimit check).
	if bodyRows == 0 {
		ir.PaddingTop = 0
		ir.RowGap = 0
	}

	hasLimit := false
	targetMax := 0
	applyLimit := func(lim int) {
		if !hasLimit || lim < targetMax {
			targetMax = lim
			hasLimit = true
		}
	}

	// 1. Zero-height-jump soft limit (only when bodyRows > 0 && (noticeRows > 0 || extRows > 0)).
	if bodyRows > 0 && (noticeRows > 0 || extRows > 0) {
		normalHeight := ir.PaddingTop + bodyRows + max(0, bodyRows-1)*ir.RowGap
		stableMax := max(normalHeight, extRows+1)
		applyLimit(stableMax)
	}

	// 2. Terminal hard limit (when heightBudget > 0).
	if heightBudget > 0 {
		var hardMax int
		if heightBudget >= 20 {
			hardMax = max(1, heightBudget-hostReservedLines)
		} else {
			hardMax = max(1, min(max(1, heightBudget-hostReservedLines), max(1, heightBudget/4)))
		}
		applyLimit(hardMax)
	}

	if !hasLimit {
		return
	}

	hudCapacity := max(0, targetMax-extRows)
	switch {
	case hudCapacity == 0:
		ir.Rows = nil
		ir.Notice = ""
		ir.PaddingTop = 0
		ir.RowGap = 0
	case hudCapacity == 1:
		ir.PaddingTop = 0
		ir.RowGap = 0
		if len(ir.Rows) > 0 {
			ir.Rows = ir.Rows[:1]
			ir.Notice = ""
		}
	default: // hudCapacity >= 2
		hudLines := func() int {
			blocks := len(ir.Rows) + noticeRows
			if blocks == 0 {
				return 0
			}
			return ir.PaddingTop + blocks + max(0, blocks-1)*ir.RowGap
		}
		for hudLines() > hudCapacity && ir.PaddingTop > 0 {
			ir.PaddingTop--
		}
		for hudLines() > hudCapacity && ir.RowGap > 0 {
			ir.RowGap--
		}
		for hudLines() > hudCapacity && len(ir.Rows) > 1 {
			ir.Rows = ir.Rows[:len(ir.Rows)-1]
		}
	}
}

func renderSegmentList(ids []string, rc renderCtx) []SegmentNode {
	var segs []SegmentNode
	for _, id := range ids {
		if seg, ok := renderSegment(id, rc); ok {
			segs = append(segs, seg)
		}
	}
	return segs
}

func segmentVisibleWidth(seg SegmentNode) int {
	w := 0
	for _, sp := range seg.Spans {
		w += SpanVisibleWidth(sp)
	}
	return w
}

func segmentsVisibleWidth(segs []SegmentNode, sep string) int {
	if len(segs) == 0 {
		return 0
	}
	sepW := MeasureVisibleWidth(sep)
	total := 0
	for i, seg := range segs {
		if i > 0 {
			total += sepW
		}
		total += segmentVisibleWidth(seg)
	}
	return total
}

func rowOverhead(leftCount, rightCount int, sep, alignMode string, rowMinGap int) int {
	sepW := MeasureVisibleWidth(sep)
	overhead := 0
	if leftCount > 1 {
		overhead += (leftCount - 1) * sepW
	}
	if rightCount > 1 {
		overhead += (rightCount - 1) * sepW
	}
	if leftCount > 0 && rightCount > 0 {
		if alignMode == "flow" {
			overhead += sepW
		} else {
			overhead += rowMinGap
		}
	}
	return overhead
}

func rowPlainText(left, right []SegmentNode, sep, alignMode string, rowMinGap int) string {
	joinSegs := func(segs []SegmentNode) string {
		if len(segs) == 0 {
			return ""
		}
		var parts []string
		for _, seg := range segs {
			var sb strings.Builder
			for _, sp := range seg.Spans {
				if sp.Capsule && sp.Text != "" {
					sb.WriteByte('[')
					sb.WriteString(sp.Text)
					sb.WriteByte(']')
				} else {
					sb.WriteString(sp.Text)
				}
			}
			parts = append(parts, sb.String())
		}
		return strings.Join(parts, sep)
	}
	l := joinSegs(left)
	r := joinSegs(right)
	if len(left) > 0 && len(right) > 0 {
		if alignMode == "flow" {
			return l + sep + r
		}
		gap := rowMinGap
		if gap < 1 {
			gap = 1
		}
		return l + strings.Repeat(" ", gap) + r
	}
	return l + r
}

func rowEffectiveWidth(left, right []SegmentNode, sep, alignMode string, rowMinGap int) int {
	leftW := segmentsVisibleWidth(left, sep)
	rightW := segmentsVisibleWidth(right, sep)
	sumW := leftW + rightW
	if len(left) > 0 && len(right) > 0 {
		if alignMode == "flow" {
			sumW += MeasureVisibleWidth(sep)
		} else {
			sumW += rowMinGap
		}
	}
	plainW := MeasureVisibleWidth(rowPlainText(left, right, sep, alignMode, rowMinGap))
	if plainW > sumW {
		return plainW
	}
	return sumW
}

func findSegmentNode(left, right []SegmentNode, id string) (SegmentNode, bool) {
	for _, s := range left {
		if s.ID == id {
			return s, true
		}
	}
	for _, s := range right {
		if s.ID == id {
			return s, true
		}
	}
	return SegmentNode{}, false
}

func hasSegmentNode(left, right []SegmentNode, id string) bool {
	_, ok := findSegmentNode(left, right, id)
	return ok
}

func removeSegmentByID(leftIDs, rightIDs *[]string, leftSegs, rightSegs *[]SegmentNode, id string) bool {
	removed := removeSegNode(leftSegs, rightSegs, id)
	if removed {
		removeID(leftIDs, id)
		removeID(rightIDs, id)
	}
	return removed
}

func removeSegNode(left, right *[]SegmentNode, id string) bool {
	for i := len(*right) - 1; i >= 0; i-- {
		if (*right)[i].ID == id {
			*right = append((*right)[:i], (*right)[i+1:]...)
			return true
		}
	}
	for i := len(*left) - 1; i >= 0; i-- {
		if (*left)[i].ID == id {
			*left = append((*left)[:i], (*left)[i+1:]...)
			return true
		}
	}
	return false
}

func removeOneCustomSegment(leftIDs, rightIDs *[]string, leftSegs, rightSegs *[]SegmentNode) bool {
	for i := len(*rightSegs) - 1; i >= 0; i-- {
		if strings.HasPrefix((*rightSegs)[i].ID, "custom:") {
			id := (*rightSegs)[i].ID
			*rightSegs = append((*rightSegs)[:i], (*rightSegs)[i+1:]...)
			removeID(rightIDs, id)
			return true
		}
	}
	for i := len(*leftSegs) - 1; i >= 0; i-- {
		if strings.HasPrefix((*leftSegs)[i].ID, "custom:") {
			id := (*leftSegs)[i].ID
			*leftSegs = append((*leftSegs)[:i], (*leftSegs)[i+1:]...)
			removeID(leftIDs, id)
			return true
		}
	}
	return false
}

func removeID(ids *[]string, id string) {
	for i := len(*ids) - 1; i >= 0; i-- {
		if (*ids)[i] == id {
			*ids = append((*ids)[:i], (*ids)[i+1:]...)
			return
		}
	}
}
