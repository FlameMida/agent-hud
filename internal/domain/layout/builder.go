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
			rawSep = "  "
		}
	}
	sep := SanitizeSeparator(rawSep)
	ellipsis := "…"
	if ascii {
		ellipsis = "."
	}

	padL, padR := effProfile.EffectivePaddingForWidth(widthBudget)
	padT := effProfile.EffectivePaddingTop()
	rowGap := effProfile.EffectiveRowGap()
	alignMode := effProfile.EffectiveAlignMode()
	minGap := effProfile.EffectiveMinGapForWidth(widthBudget)

	hostWidth := widthBudget
	contentWidth := 0
	if hostWidth > 0 {
		padL, padR = shrinkMarginsDeterministic(hostWidth, padL, padR)
		contentWidth = hostWidth - padL - padR
	}

	narrow := effProfile.IsNarrow(hostWidth)
	tiny := hostWidth > 0 && hostWidth < 76
	effectivePathMaxLen := effProfile.EffectivePathMaxLength()
	if tiny {
		if effectivePathMaxLen > 14 {
			effectivePathMaxLen = 14
		}
	} else if narrow {
		if effectivePathMaxLen > 24 {
			effectivePathMaxLen = 24
		}
	}

	baseRC := renderCtx{
		state:               state,
		profile:             effProfile,
		theme:               theme,
		thresholds:          thresholds,
		sep:                 sep,
		narrow:              narrow,
		tiny:                tiny,
		ascii:               ascii,
		effectivePathMaxLen: effectivePathMaxLen,
		tr:                  b.tr,
	}

	var hidden map[string]struct{}
	if narrow {
		hidden = config.ExpandHiddenSegments(effProfile.Layout.Narrow.HideSegments)
	}

	var rowPlans []adaptiveRowPlan
	if effProfile.UsesExplicitRowsForWidth(state.HostID, hostWidth) {
		unfilteredRows := unfilteredExplicitRows(effProfile, narrow)
		baseRC.hasDeclaredSandbox = rowsDeclareSegment(unfilteredRows, "sandbox") || hasHiddenSegment(hidden, "sandbox")
		rowSpecs := effProfile.EffectiveRows(state.HostID, hostWidth)
		rowPlans = make([]adaptiveRowPlan, 0, len(rowSpecs))
		for _, rs := range rowSpecs {
			cg := map[string]string{
				"tools":       "activity",
				"agents":      "activity",
				"tasks":       "activity",
				"mcp":         "bottom_left",
				"environment": "bottom_left",
			}
			if narrow {
				cg["cache"] = "metric"
				cg["tokens"] = "metric"
			}
			rowPlans = append(rowPlans, adaptiveRowPlan{
				RowSpec:       rs,
				role:          inferRowRole(len(rowPlans), rs),
				compactGroups: cg,
			})
		}
	} else {
		presetName := effProfile.EffectivePreset(state.HostID)
		baseRC.hasDeclaredSandbox = presetDeclaresSandbox(presetName) || hasHiddenSegment(hidden, "sandbox")
		facts := computeLayoutStateFacts(baseRC, hidden)
		rowPlans = resolveAdaptivePresetRows(presetName, narrow, tiny, facts, hidden)
	}

	// Identify dual-row quota pair (quota:primary + quota:secondary on two distinct rows) for
	// bounded <=3-step shared degradation convergence and cross-row window-semantic alignment.
	primaryIdx, secondaryIdx := findDualQuotaRowIndices(rowPlans)
	fams := splitQuotaFamilies(state.Quotas, baseRC)
	hasDualQuotaPair := primaryIdx >= 0 && secondaryIdx >= 0 && primaryIdx != secondaryIdx && len(fams) >= 2

	builtRows := make([]RowNode, len(rowPlans))
	builtOK := make([]bool, len(rowPlans))

	if hasDualQuotaPair {
		builtRows[primaryIdx], builtOK[primaryIdx], builtRows[secondaryIdx], builtOK[secondaryIdx] =
			buildDualQuotaRowsConverged(rowPlans[primaryIdx], rowPlans[secondaryIdx], baseRC, fams, contentWidth, alignMode, minGap, ellipsis)
		if builtOK[primaryIdx] {
			builtRows[primaryIdx].Role = rowPlans[primaryIdx].role
		}
		if builtOK[secondaryIdx] {
			builtRows[secondaryIdx].Role = rowPlans[secondaryIdx].role
		}
	}

	for i, rp := range rowPlans {
		if hasDualQuotaPair && (i == primaryIdx || i == secondaryIdx) {
			continue
		}
		rowRC := makeRowRenderCtx(baseRC, rp)
		row, _, ok := buildSingleRowWithDiag(rp.RowSpec, rowRC, contentWidth, alignMode, minGap, ellipsis)
		if ok {
			row.Role = rp.role
		}
		builtRows[i] = row
		builtOK[i] = ok
	}

	var rows []RowNode
	for i := range builtRows {
		if builtOK[i] {
			rows = append(rows, builtRows[i])
		}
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

type layoutStateFacts struct {
	QuotaFamilyCount int
	HasQuota         bool
	HasTools         bool
	HasAgents        bool
	HasTasks         bool
	HasSpeed         bool
	HasSandbox       bool
	HasCost          bool
	HasTokens        bool
	HasCache         bool
}

type adaptiveRowPlan struct {
	config.RowSpec
	role                  RowRole
	compactGroups         map[string]string
	tokensShortOnly       bool
	speedShort            bool
	costCompact           bool
	quotaForcePercentOnly bool
	quotaOmitReset        bool
	quotaFirstOnly        bool
}

func inferRowRole(rowIdx int, rs config.RowSpec) RowRole {
	if rowIdx == 0 {
		return RowRoleIdentity
	}
	hasContext := rowSpecContains(rs, "context")
	if hasContext {
		return RowRoleMetrics
	}
	hasSecQuota := rowSpecContains(rs, "quota:secondary")
	hasPriQuota := rowSpecContains(rs, "quota:primary") || rowSpecContains(rs, "quota")
	hasBottom := rowSpecContains(rs, "mcp") || rowSpecContains(rs, "sandbox") || rowSpecContains(rs, "speed")
	if hasSecQuota {
		return RowRoleSecondaryQuota
	}
	if hasPriQuota {
		return RowRolePrimaryQuota
	}
	if hasBottom {
		return RowRoleBottom
	}
	return RowRoleActivity
}

func hasHiddenSegment(hidden map[string]struct{}, id string) bool {
	if len(hidden) == 0 {
		return false
	}
	_, ok := hidden[id]
	return ok
}

func unfilteredExplicitRows(eff config.Profile, narrow bool) []config.RowSpec {
	hasExplicitNarrow := len(eff.Layout.Narrow.Rows) > 0
	if eff.ProvenanceResolved {
		hasExplicitNarrow = eff.ExplicitNarrowRows && len(eff.Layout.Narrow.Rows) > 0
	}
	if narrow && hasExplicitNarrow {
		return eff.Layout.Narrow.Rows
	}
	return eff.Layout.Rows
}

func rowsDeclareSegment(rows []config.RowSpec, id string) bool {
	for _, r := range rows {
		for _, s := range r.Left {
			if s == id {
				return true
			}
		}
		for _, s := range r.Right {
			if s == id {
				return true
			}
		}
	}
	return false
}

func presetDeclaresSandbox(presetName string) bool {
	switch strings.ToLower(strings.TrimSpace(presetName)) {
	case "full", "compact":
		return true
	default:
		return false
	}
}

func computeLayoutStateFacts(rc renderCtx, hidden map[string]struct{}) layoutStateFacts {
	canShow := func(id string) bool {
		return !hasHiddenSegment(hidden, id)
	}
	var facts layoutStateFacts
	fams := splitQuotaFamilies(rc.state.Quotas, rc)
	if len(fams) >= 1 && canShow("quota:primary") {
		facts.QuotaFamilyCount = 1
		if len(fams) >= 2 && canShow("quota:secondary") {
			facts.QuotaFamilyCount = 2
		}
		facts.HasQuota = true
	}
	if canShow("tools") {
		_, facts.HasTools = renderTools(rc)
	}
	if canShow("agents") {
		_, facts.HasAgents = renderAgents(rc)
	}
	if canShow("tasks") {
		_, facts.HasTasks = renderTasks(rc)
	}
	if canShow("speed") {
		_, facts.HasSpeed = renderSpeed(rc)
	}
	if canShow("sandbox") {
		_, facts.HasSandbox = renderSandbox(rc)
	}
	if canShow("cost") {
		_, facts.HasCost = renderCost(rc)
	}
	if canShow("tokens") {
		_, facts.HasTokens = renderTokens(rc)
	}
	if canShow("cache") {
		_, facts.HasCache = renderCache(rc)
	}
	return facts
}

func filterRowPlanByHidden(rp adaptiveRowPlan, hidden map[string]struct{}) (adaptiveRowPlan, bool) {
	if len(hidden) == 0 {
		return rp, len(rp.Left) > 0 || len(rp.Right) > 0
	}
	filterSide := func(ids []string) []string {
		var out []string
		for _, id := range ids {
			if !hasHiddenSegment(hidden, id) {
				out = append(out, id)
			}
		}
		return out
	}
	rp.Left = filterSide(rp.Left)
	rp.Right = filterSide(rp.Right)
	return rp, len(rp.Left) > 0 || len(rp.Right) > 0
}

func resolveAdaptivePresetRows(presetName string, narrow, tiny bool, facts layoutStateFacts, hidden map[string]struct{}) []adaptiveRowPlan {
	hasActivity := facts.HasTools || facts.HasAgents || facts.HasTasks
	hasBottomRight := facts.HasSandbox || facts.HasSpeed
	isBusy := facts.HasCache || facts.HasTokens || facts.HasSpeed || hasActivity

	actGroup := map[string]string{"tools": "activity", "agents": "activity", "tasks": "activity"}
	botLeftGroup := map[string]string{"mcp": "bottom_left", "environment": "bottom_left"}
	agyBotLeftGroup := map[string]string{"mcp": "bottom_left", "agents": "bottom_left", "tasks": "bottom_left"}
	metricGroup := map[string]string{"cache": "metric", "tokens": "metric", "speed": "metric"}

	var raw []adaptiveRowPlan

	switch strings.ToLower(strings.TrimSpace(presetName)) {
	case "zen":
		if !narrow {
			raw = []adaptiveRowPlan{
				{RowSpec: config.RowSpec{Left: []string{"status", "model", "context"}}, role: RowRoleIdentity},
			}
		} else {
			raw = []adaptiveRowPlan{
				{RowSpec: config.RowSpec{Left: []string{"status", "model"}, Right: []string{"context"}}, role: RowRoleIdentity},
			}
		}

	case "minimal":
		rightChoice := []string{"duration"}
		costCompact := false
		if facts.HasQuota {
			rightChoice = []string{"quota:primary"}
		} else if facts.HasCost {
			rightChoice = []string{"cost"}
			costCompact = true
		}
		if !narrow {
			raw = []adaptiveRowPlan{
				{
					RowSpec:               config.RowSpec{Left: []string{"status", "model", "context", "project", "git"}, Right: rightChoice},
					role:                  RowRoleIdentity,
					costCompact:           costCompact,
					quotaForcePercentOnly: true,
					quotaFirstOnly:        true,
				},
			}
		} else {
			raw = []adaptiveRowPlan{
				{RowSpec: config.RowSpec{Left: []string{"status", "model"}, Right: []string{"context"}}, role: RowRoleIdentity},
				{
					RowSpec:               config.RowSpec{Left: []string{"project", "git"}, Right: rightChoice},
					role:                  RowRoleMetrics,
					costCompact:           costCompact,
					quotaForcePercentOnly: true,
					quotaOmitReset:        true,
				},
			}
		}

	case "compact":
		if !narrow {
			raw = append(raw, adaptiveRowPlan{
				RowSpec: config.RowSpec{Left: []string{"status", "model", "project", "git"}, Right: []string{"duration", "cost"}},
				role:    RowRoleIdentity,
			})
			if facts.HasQuota {
				raw = append(raw, adaptiveRowPlan{
					RowSpec: config.RowSpec{Left: []string{"context", "cache"}, Right: []string{"quota:primary"}},
					role:    RowRoleMetrics,
				})
			} else {
				raw = append(raw, adaptiveRowPlan{
					RowSpec: config.RowSpec{Left: []string{"context", "cache"}, Right: []string{"sandbox", "speed"}},
					role:    RowRoleMetrics,
				})
			}
			if facts.QuotaFamilyCount >= 2 {
				if hasActivity {
					raw = append(raw, adaptiveRowPlan{
						RowSpec:       config.RowSpec{Left: []string{"tools", "agents", "tasks"}, Right: []string{"quota:secondary"}},
						role:          RowRoleSecondaryQuota,
						compactGroups: actGroup,
					})
				} else {
					raw = append(raw, adaptiveRowPlan{
						RowSpec: config.RowSpec{Left: []string{"sandbox", "speed"}, Right: []string{"quota:secondary"}},
						role:    RowRoleSecondaryQuota,
					})
				}
			}
		} else {
			raw = append(raw,
				adaptiveRowPlan{RowSpec: config.RowSpec{Left: []string{"status", "model"}, Right: []string{"duration", "cost"}}, role: RowRoleIdentity},
				adaptiveRowPlan{RowSpec: config.RowSpec{Left: []string{"project", "git"}, Right: []string{"context"}}, role: RowRoleMetrics},
			)
			switch {
			case facts.QuotaFamilyCount >= 2:
				raw = append(raw, adaptiveRowPlan{
					RowSpec:               config.RowSpec{Left: []string{"cache", "speed"}, Right: []string{"quota:primary"}},
					role:                  RowRolePrimaryQuota,
					compactGroups:         metricGroup,
					speedShort:            true,
					quotaForcePercentOnly: true,
				})
				if hasActivity {
					raw = append(raw, adaptiveRowPlan{
						RowSpec:               config.RowSpec{Left: []string{"tools", "agents", "tasks"}, Right: []string{"quota:secondary"}},
						role:                  RowRoleSecondaryQuota,
						compactGroups:         actGroup,
						quotaForcePercentOnly: true,
					})
				} else {
					raw = append(raw, adaptiveRowPlan{
						RowSpec:               config.RowSpec{Left: []string{"mcp"}, Right: []string{"quota:secondary"}},
						role:                  RowRoleSecondaryQuota,
						quotaForcePercentOnly: true,
					})
				}
			case facts.QuotaFamilyCount == 1:
				raw = append(raw, adaptiveRowPlan{
					RowSpec:               config.RowSpec{Left: []string{"quota:primary"}, Right: []string{"speed"}},
					role:                  RowRolePrimaryQuota,
					speedShort:            true,
					quotaForcePercentOnly: tiny,
				})
			case isBusy:
				raw = append(raw, adaptiveRowPlan{
					RowSpec:         config.RowSpec{Left: []string{"cache", "tokens"}, Right: []string{"sandbox", "speed"}},
					role:            RowRoleBottom,
					compactGroups:   metricGroup,
					tokensShortOnly: true,
				})
			}
		}

	default: // "full"
		if !narrow {
			raw = append(raw, adaptiveRowPlan{
				RowSpec: config.RowSpec{Left: []string{"status", "model", "project", "git"}, Right: []string{"duration", "cost"}},
				role:    RowRoleIdentity,
			})
			if facts.HasQuota {
				raw = append(raw, adaptiveRowPlan{
					RowSpec:         config.RowSpec{Left: []string{"context", "cache", "tokens"}, Right: []string{"quota:primary"}},
					role:            RowRoleMetrics,
					tokensShortOnly: true,
				})
			} else {
				raw = append(raw, adaptiveRowPlan{
					RowSpec: config.RowSpec{Left: []string{"context", "cache"}, Right: []string{"tokens"}},
					role:    RowRoleMetrics,
				})
			}
			if !hasActivity && !hasBottomRight && facts.QuotaFamilyCount >= 2 {
				raw = append(raw, adaptiveRowPlan{
					RowSpec:       config.RowSpec{Left: []string{"mcp", "environment"}, Right: []string{"quota:secondary"}},
					role:          RowRoleBottom,
					compactGroups: botLeftGroup,
				})
			} else {
				if hasActivity || facts.QuotaFamilyCount >= 2 {
					r3Role := RowRoleActivity
					if facts.QuotaFamilyCount >= 2 {
						r3Role = RowRoleSecondaryQuota
					}
					raw = append(raw, adaptiveRowPlan{
						RowSpec:       config.RowSpec{Left: []string{"tools", "agents", "tasks"}, Right: []string{"quota:secondary"}},
						role:          r3Role,
						compactGroups: actGroup,
					})
				}
				raw = append(raw, adaptiveRowPlan{
					RowSpec:       config.RowSpec{Left: []string{"mcp", "environment"}, Right: []string{"sandbox", "speed"}},
					role:          RowRoleBottom,
					compactGroups: botLeftGroup,
				})
			}
		} else {
			raw = append(raw,
				adaptiveRowPlan{RowSpec: config.RowSpec{Left: []string{"status", "model"}, Right: []string{"duration", "cost"}}, role: RowRoleIdentity},
				adaptiveRowPlan{RowSpec: config.RowSpec{Left: []string{"project", "git"}, Right: []string{"context"}}, role: RowRoleMetrics},
			)
			switch {
			case facts.QuotaFamilyCount >= 2:
				r3Left := []string{"cache", "tokens"}
				if tiny {
					r3Left = []string{"cache"}
				}
				raw = append(raw, adaptiveRowPlan{
					RowSpec:               config.RowSpec{Left: r3Left, Right: []string{"quota:primary"}},
					role:                  RowRolePrimaryQuota,
					compactGroups:         metricGroup,
					tokensShortOnly:       true,
					quotaForcePercentOnly: true,
				})
				raw = append(raw, adaptiveRowPlan{
					RowSpec:               config.RowSpec{Left: []string{"tools"}, Right: []string{"quota:secondary"}},
					role:                  RowRoleSecondaryQuota,
					quotaForcePercentOnly: true,
				})
				botLeft := []string{"mcp", "agents", "tasks"}
				if tiny {
					botLeft = []string{"mcp"}
				}
				raw = append(raw, adaptiveRowPlan{
					RowSpec:       config.RowSpec{Left: botLeft, Right: []string{"sandbox", "speed"}},
					role:          RowRoleBottom,
					compactGroups: agyBotLeftGroup,
				})
			case facts.QuotaFamilyCount == 1:
				r3Right := []string{"cache", "tokens"}
				if tiny {
					r3Right = []string{"tokens"}
				}
				raw = append(raw, adaptiveRowPlan{
					RowSpec:               config.RowSpec{Left: []string{"quota:primary"}, Right: r3Right},
					role:                  RowRolePrimaryQuota,
					compactGroups:         metricGroup,
					tokensShortOnly:       true,
					quotaForcePercentOnly: tiny,
				})
				if hasActivity {
					raw = append(raw, adaptiveRowPlan{
						RowSpec:       config.RowSpec{Left: []string{"tools", "agents", "tasks"}},
						role:          RowRoleActivity,
						compactGroups: actGroup,
					})
				}
				raw = append(raw, adaptiveRowPlan{
					RowSpec: config.RowSpec{Left: []string{"mcp"}, Right: []string{"sandbox", "speed"}},
					role:    RowRoleBottom,
				})
			default:
				if isBusy {
					raw = append(raw, adaptiveRowPlan{
						RowSpec: config.RowSpec{Left: []string{"cache"}, Right: []string{"tokens"}},
						role:    RowRoleActivity,
					})
					if hasActivity {
						raw = append(raw, adaptiveRowPlan{
							RowSpec:       config.RowSpec{Left: []string{"tools", "agents", "tasks"}},
							role:          RowRoleActivity,
							compactGroups: actGroup,
						})
					}
				}
				raw = append(raw, adaptiveRowPlan{
					RowSpec: config.RowSpec{Left: []string{"mcp"}, Right: []string{"sandbox", "speed"}},
					role:    RowRoleBottom,
				})
			}
		}
	}

	if !narrow || len(hidden) == 0 {
		return raw
	}
	out := make([]adaptiveRowPlan, 0, len(raw))
	for _, rp := range raw {
		if filtered, ok := filterRowPlanByHidden(rp, hidden); ok {
			out = append(out, filtered)
		}
	}
	return out
}

var (
	l5aDropOrder = []string{
		"session", "environment", "memory", "custom:*",
		"mcp", "tasks", "agents", "duration", "tokens", "cache", "sandbox",
	}
	l5cDropOrder = []string{
		"speed", "git", "project", "tools", "quota:secondary", "quota:primary", "quota", "cost",
	}
)

type sharedQuotaMode uint8

const (
	sharedQuotaFull sharedQuotaMode = iota
	sharedQuotaPercentWithReset
	sharedQuotaPercentNoReset
	sharedQuotaUnalignedCompact
)

func makeRowRenderCtx(baseRC renderCtx, rp adaptiveRowPlan) renderCtx {
	rc := baseRC
	rc.compactGroups = rp.compactGroups
	rc.tokensShortOnly = rp.tokensShortOnly
	rc.speedShort = rp.speedShort
	rc.costCompact = rp.costCompact
	rc.quotaForcePercentOnly = rp.quotaForcePercentOnly
	rc.quotaOmitReset = rp.quotaOmitReset
	rc.quotaFirstOnly = rp.quotaFirstOnly
	return rc
}

func rowSpecContains(rs config.RowSpec, id string) bool {
	for _, s := range rs.Left {
		if s == id {
			return true
		}
	}
	for _, s := range rs.Right {
		if s == id {
			return true
		}
	}
	return false
}

func findDualQuotaRowIndices(plans []adaptiveRowPlan) (primaryIdx, secondaryIdx int) {
	primaryIdx, secondaryIdx = -1, -1
	for i, rp := range plans {
		if primaryIdx < 0 && rowSpecContains(rp.RowSpec, "quota:primary") {
			primaryIdx = i
		}
		if secondaryIdx < 0 && rowSpecContains(rp.RowSpec, "quota:secondary") {
			secondaryIdx = i
		}
	}
	return primaryIdx, secondaryIdx
}

func applySharedQuotaModeToRC(rc *renderCtx, mode sharedQuotaMode) {
	switch mode {
	case sharedQuotaFull:
		rc.sharedQuotaLock = true
	case sharedQuotaPercentWithReset:
		rc.sharedQuotaLock = true
		rc.quotaForcePercentOnly = true
	case sharedQuotaPercentNoReset:
		rc.sharedQuotaLock = true
		rc.quotaForcePercentOnly = true
		rc.quotaOmitReset = true
	case sharedQuotaUnalignedCompact:
		rc.sharedQuotaLock = false
		rc.quotaForcePercentOnly = true
		rc.quotaOmitReset = true
	}
}

func buildDualQuotaRowsConverged(
	pPlan, sPlan adaptiveRowPlan,
	baseRC renderCtx,
	fams [][]hud.QuotaBucket,
	contentWidth int,
	alignMode string,
	minGap int,
	ellipsis string,
) (pRow RowNode, pOK bool, sRow RowNode, sOK bool) {
	mode := sharedQuotaFull
	if baseRC.tiny {
		mode = sharedQuotaPercentNoReset
	} else if pPlan.quotaForcePercentOnly || sPlan.quotaForcePercentOnly {
		mode = sharedQuotaPercentWithReset
		if pPlan.quotaOmitReset || sPlan.quotaOmitReset {
			mode = sharedQuotaPercentNoReset
		}
	}

	// Strictly bounded convergence: at most 3 step-down transitions (0 -> 1 -> 2 -> 3).
	for step := 0; step <= 3; step++ {
		pRC := makeRowRenderCtx(baseRC, pPlan)
		sRC := makeRowRenderCtx(baseRC, sPlan)
		applySharedQuotaModeToRC(&pRC, mode)
		applySharedQuotaModeToRC(&sRC, mode)

		if mode < sharedQuotaUnalignedCompact {
			alignRC := pRC
			alignRC.quotaForcePercentOnly = pRC.quotaForcePercentOnly || sRC.quotaForcePercentOnly
			alignRC.quotaOmitReset = pRC.quotaOmitReset || sRC.quotaOmitReset
			alignSpec := computeQuotaAlignSpec(fams, alignRC)
			pRC.quotaAlign = alignSpec
			sRC.quotaAlign = alignSpec
		} else {
			pRC.quotaAlign = nil
			sRC.quotaAlign = nil
		}

		var pNeedStepDown, sNeedStepDown bool
		pRow, pNeedStepDown, pOK = buildSingleRowWithDiag(pPlan.RowSpec, pRC, contentWidth, alignMode, minGap, ellipsis)
		sRow, sNeedStepDown, sOK = buildSingleRowWithDiag(sPlan.RowSpec, sRC, contentWidth, alignMode, minGap, ellipsis)

		if contentWidth <= 0 || mode >= sharedQuotaUnalignedCompact || (!pNeedStepDown && !sNeedStepDown) {
			return pRow, pOK, sRow, sOK
		}
		mode++
	}
	return pRow, pOK, sRow, sOK
}

func buildSingleRow(rs config.RowSpec, baseRC renderCtx, contentWidth int, alignMode string, minGap int, ellipsis string) (RowNode, bool) {
	row, _, ok := buildSingleRowWithDiag(rs, baseRC, contentWidth, alignMode, minGap, ellipsis)
	return row, ok
}

func buildSingleRowWithDiag(rs config.RowSpec, baseRC renderCtx, contentWidth int, alignMode string, minGap int, ellipsis string) (RowNode, bool, bool) {
	ds := degradeState{
		rowMinGap: minGap,
	}
	// Narrow (76..109) keeps full narrow details and only triggers L1->L5 on overflow.
	// Only tiny (<76) enables compact tiny defaults up front.
	if baseRC.tiny {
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
		return RowNode{}, false, false
	}
	if contentWidth <= 0 {
		return RowNode{Left: leftSegs, Right: rightSegs, MinGap: ds.rowMinGap}, false, true
	}

	sep := baseRC.sep
	ascii := baseRC.ascii
	fits := func() bool {
		return rowEffectiveWidth(leftSegs, rightSegs, sep, alignMode, ds.rowMinGap, ascii) <= contentWidth
	}
	if fits() {
		return RowNode{Left: leftSegs, Right: rightSegs, MinGap: ds.rowMinGap}, false, true
	}

	// Helper for L1 dynamic path compression (with 8-col floor and L2 git escalation guard).
	runL1 := func() (done bool) {
		projSeg, hasProj := findSegmentNode(leftSegs, rightSegs, "project")
		if !hasProj || len(projSeg.Spans) == 0 {
			return false
		}
		naturalPathW := SpanVisibleWidth(projSeg.Spans[0])
		rowW := rowEffectiveWidth(leftSegs, rightSegs, sep, alignMode, ds.rowMinGap, ascii)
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
		return RowNode{Left: leftSegs, Right: rightSegs, MinGap: ds.rowMinGap}, false, true
	}

	// L2: Git compact (without prematurely shrinking bars or stripping details), then re-run L1 once.
	if !ds.gitCompact && hasSegmentNode(leftSegs, rightSegs, "git") {
		ds.gitCompact = true
		ds.pathBudget = 0
		leftSegs, rightSegs = renderWith(ds)
		if fits() {
			return RowNode{Left: leftSegs, Right: rightSegs, MinGap: ds.rowMinGap}, false, true
		}
		if runL1() {
			return RowNode{Left: leftSegs, Right: rightSegs, MinGap: ds.rowMinGap}, false, true
		}
	}

	// L3: Monotonic bar shrink (min(wide, narrow)) + secondary quota percent-only.
	if !ds.compactBars {
		ds.compactBars = true
		leftSegs, rightSegs = renderWith(ds)
		if fits() {
			return RowNode{Left: leftSegs, Right: rightSegs, MinGap: ds.rowMinGap}, false, true
		}
	}

	// L4: Strip secondary parentheticals/suffixes (incl. (+N)), then re-run L1 once.
	if !ds.stripDetails {
		ds.stripDetails = true
		ds.pathBudget = 0
		leftSegs, rightSegs = renderWith(ds)
		if fits() {
			return RowNode{Left: leftSegs, Right: rightSegs, MinGap: ds.rowMinGap}, false, true
		}
		if runL1() {
			return RowNode{Left: leftSegs, Right: rightSegs, MinGap: ds.rowMinGap}, false, true
		}
	}

	// Dual-row shared quota convergence hook: when quota format is locked by sharedQuotaMode
	// and the row still overflows after L1..L4, signal the dual-row coordinator to step down
	// BOTH rows symmetrically before dropping segments on only one row.
	if baseRC.sharedQuotaLock && !fits() {
		return RowNode{Left: leftSegs, Right: rightSegs, MinGap: ds.rowMinGap}, true, true
	}

	// L5a: Low-priority segment drop (first fit stops immediately; empty row collapses).
	for _, target := range l5aDropOrder {
		if target == "custom:*" {
			for removeOneCustomSegment(&leftIDs, &rightIDs, &leftSegs, &rightSegs) {
				if len(leftSegs) == 0 && len(rightSegs) == 0 {
					return RowNode{}, false, false
				}
				if fits() {
					return RowNode{Left: leftSegs, Right: rightSegs, MinGap: ds.rowMinGap}, false, true
				}
			}
			continue
		}
		if removeSegmentByID(&leftIDs, &rightIDs, &leftSegs, &rightSegs, target) {
			if len(leftSegs) == 0 && len(rightSegs) == 0 {
				return RowNode{}, false, false
			}
			if fits() {
				return RowNode{Left: leftSegs, Right: rightSegs, MinGap: ds.rowMinGap}, false, true
			}
		}
	}

	// L5b: Quota/speed protection across all quota capability slots (quota, quota:primary, quota:secondary).
	if hasSegmentNode(leftSegs, rightSegs, "speed") && hasQuotaSegmentNode(leftSegs, rightSegs) && !fits() {
		if !ds.quotaPrimaryPercentOnly {
			ds.quotaPrimaryPercentOnly = true
			leftSegs, rightSegs = renderWith(ds)
			if fits() {
				return RowNode{Left: leftSegs, Right: rightSegs, MinGap: ds.rowMinGap}, false, true
			}
		}
		if alignMode == "between" && len(leftSegs) > 0 && len(rightSegs) > 0 && ds.rowMinGap > 1 {
			ds.rowMinGap = 1
			if fits() {
				return RowNode{Left: leftSegs, Right: rightSegs, MinGap: ds.rowMinGap}, false, true
			}
		}
	}

	// L5c: Remaining non-core drop, then rowMinGap step-down, then core segment feasible allocation.
	for _, target := range l5cDropOrder {
		if removeSegmentByID(&leftIDs, &rightIDs, &leftSegs, &rightSegs, target) {
			if len(leftSegs) == 0 && len(rightSegs) == 0 {
				return RowNode{}, false, false
			}
			if fits() {
				return RowNode{Left: leftSegs, Right: rightSegs, MinGap: ds.rowMinGap}, false, true
			}
		}
	}
	if alignMode == "between" && len(leftSegs) > 0 && len(rightSegs) > 0 && ds.rowMinGap > 1 {
		ds.rowMinGap = 1
		if fits() {
			return RowNode{Left: leftSegs, Right: rightSegs, MinGap: ds.rowMinGap}, false, true
		}
	}

	// Try stripping context bar to percent-only before eliminating core segments.
	if !ds.contextPercentOnly && hasSegmentNode(leftSegs, rightSegs, "context") && !fits() {
		ds.contextPercentOnly = true
		leftSegs, rightSegs = renderWith(ds)
		if fits() {
			return RowNode{Left: leftSegs, Right: rightSegs, MinGap: ds.rowMinGap}, false, true
		}
	}

	// Core segment feasible elimination & budget allocation.
	leftSegs, rightSegs = allocateCoreRow(leftSegs, rightSegs, contentWidth, sep, alignMode, ds.rowMinGap, ellipsis, ascii)
	leftSegs = pruneEmptySegments(leftSegs)
	rightSegs = pruneEmptySegments(rightSegs)
	if len(leftSegs) == 0 && len(rightSegs) == 0 {
		return RowNode{}, false, false
	}

	// Final whole-line plain-text re-measure guard (catches any cross-segment grapheme inflation).
	leftSegs, rightSegs = enforceWholeLineWidthGuard(leftSegs, rightSegs, contentWidth, sep, alignMode, ds.rowMinGap, ellipsis, ascii)
	leftSegs = pruneEmptySegments(leftSegs)
	rightSegs = pruneEmptySegments(rightSegs)
	if len(leftSegs) == 0 && len(rightSegs) == 0 {
		return RowNode{}, false, false
	}
	return RowNode{Left: leftSegs, Right: rightSegs, MinGap: ds.rowMinGap}, false, true
}

func pruneEmptySegments(segs []SegmentNode) []SegmentNode {
	if len(segs) == 0 {
		return nil
	}
	out := segs[:0]
	for _, s := range segs {
		if segmentVisibleWidth(s) > 0 {
			out = append(out, s)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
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

func allocateCoreRow(left, right []SegmentNode, contentWidth int, sep, alignMode string, rowMinGap int, ellipsis string, ascii bool) ([]SegmentNode, []SegmentNode) {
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
		overhead := rowOverhead(left, right, sep, alignMode, rowMinGap, ascii)
		if sumMinW()+overhead <= contentWidth {
			break
		}
		if !dropLowestCore() {
			break
		}
		if rowEffectiveWidth(left, right, sep, alignMode, rowMinGap, ascii) <= contentWidth {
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

	overhead := rowOverhead(left, right, sep, alignMode, rowMinGap, ascii)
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

func enforceWholeLineWidthGuard(left, right []SegmentNode, contentWidth int, sep, alignMode string, rowMinGap int, ellipsis string, ascii bool) ([]SegmentNode, []SegmentNode) {
	for iter := 0; iter < 64; iter++ {
		w := rowEffectiveWidth(left, right, sep, alignMode, rowMinGap, ascii)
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
		return SegmentNode{ID: seg.ID, CompactGroup: seg.CompactGroup}
	}
	if segmentVisibleWidth(seg) <= maxCols && MeasureVisibleWidth(rowPlainText([]SegmentNode{seg}, nil, "", "flow", 0, false)) <= maxCols {
		return seg
	}
	if len(seg.Spans) == 1 {
		sp := TruncateSpanToWidth(seg.Spans[0], maxCols, ellipsis)
		if sp.Text == "" {
			return SegmentNode{ID: seg.ID, CompactGroup: seg.CompactGroup}
		}
		return SegmentNode{ID: seg.ID, Spans: []Span{sp}, CompactGroup: seg.CompactGroup}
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
	res := SegmentNode{ID: seg.ID, Spans: out, CompactGroup: seg.CompactGroup}
	if MeasureVisibleWidth(rowPlainText([]SegmentNode{res}, nil, "", "flow", 0, false)) > maxCols {
		var sb strings.Builder
		for _, sp := range seg.Spans {
			sb.WriteString(sp.Text)
		}
		role := RoleDefault
		if len(seg.Spans) > 0 {
			role = seg.Spans[0].Role
		}
		res = SegmentNode{
			ID:           seg.ID,
			CompactGroup: seg.CompactGroup,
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
		stableMax := max(normalHeight, 1+noticeRows+extRows)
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
	ApplyVerticalBudgetWithCapacity(ir, hudCapacity)
}

// ApplyVerticalBudgetWithCapacity enforces a direct HUD line capacity budget on ir,
// stripping PaddingTop and RowGap first, then dropping body rows strictly in semantic priority order:
// activity -> secondary_quota -> primary_quota -> bottom -> metrics (preserving identity last).
func ApplyVerticalBudgetWithCapacity(ir *LayoutIR, hudCapacity int) {
	if ir == nil {
		return
	}
	if hudCapacity < 0 {
		hudCapacity = 0
	}
	hasNotice := strings.TrimSpace(SanitizeText(ir.Notice)) != ""
	noticeRows := 0
	if hasNotice {
		noticeRows = 1
	}
	if len(ir.Rows) == 0 {
		ir.PaddingTop = 0
		ir.RowGap = 0
	}
	switch hudCapacity {
	case 0:
		ir.Rows = nil
		ir.Notice = ""
		ir.PaddingTop = 0
		ir.RowGap = 0
	case 1:
		ir.PaddingTop = 0
		ir.RowGap = 0
		if len(ir.Rows) > 0 {
			for len(ir.Rows) > 1 {
				ir.Rows = dropLowestPriorityRow(ir.Rows)
			}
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
			ir.Rows = dropLowestPriorityRow(ir.Rows)
		}
	}
}

func verticalDropRank(role RowRole, idx int) int {
	switch role {
	case RowRoleActivity:
		return 1
	case RowRoleSecondaryQuota:
		return 2
	case RowRolePrimaryQuota:
		return 3
	case RowRoleBottom:
		return 4
	case RowRoleMetrics:
		return 5
	case RowRoleIdentity:
		return 6
	default:
		if idx == 0 {
			return 6
		}
		return 1
	}
}

func dropLowestPriorityRow(rows []RowNode) []RowNode {
	if len(rows) <= 1 {
		return rows
	}
	dropIdx := len(rows) - 1
	minRank := verticalDropRank(rows[dropIdx].Role, dropIdx)
	for i := len(rows) - 2; i >= 0; i-- {
		rank := verticalDropRank(rows[i].Role, i)
		if rank < minRank {
			minRank = rank
			dropIdx = i
		}
	}
	out := make([]RowNode, 0, len(rows)-1)
	out = append(out, rows[:dropIdx]...)
	out = append(out, rows[dropIdx+1:]...)
	return out
}

func renderSegmentList(ids []string, rc renderCtx) []SegmentNode {
	var segs []SegmentNode
	for _, id := range ids {
		if seg, ok := renderSegment(id, rc); ok {
			if rc.compactGroups != nil {
				if grp, ok := rc.compactGroups[id]; ok {
					seg.CompactGroup = grp
				}
			}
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

func segmentsVisibleWidth(segs []SegmentNode, mainSep string, ascii bool) int {
	if len(segs) == 0 {
		return 0
	}
	total := 0
	for i, seg := range segs {
		if i > 0 {
			total += MeasureVisibleWidth(InterSegmentSeparator(segs[i-1], seg, mainSep, ascii))
		}
		total += segmentVisibleWidth(seg)
	}
	return total
}

func rowOverhead(left, right []SegmentNode, mainSep, alignMode string, rowMinGap int, ascii bool) int {
	overhead := 0
	for i := 1; i < len(left); i++ {
		overhead += MeasureVisibleWidth(InterSegmentSeparator(left[i-1], left[i], mainSep, ascii))
	}
	for i := 1; i < len(right); i++ {
		overhead += MeasureVisibleWidth(InterSegmentSeparator(right[i-1], right[i], mainSep, ascii))
	}
	if len(left) > 0 && len(right) > 0 {
		if alignMode == "flow" {
			overhead += MeasureVisibleWidth(mainSep)
		} else {
			overhead += rowMinGap
		}
	}
	return overhead
}

func rowPlainText(left, right []SegmentNode, mainSep, alignMode string, rowMinGap int, ascii bool) string {
	joinSegs := func(segs []SegmentNode) string {
		if len(segs) == 0 {
			return ""
		}
		var sb strings.Builder
		for i, seg := range segs {
			if i > 0 {
				sb.WriteString(InterSegmentSeparator(segs[i-1], seg, mainSep, ascii))
			}
			for _, sp := range seg.Spans {
				if sp.Capsule && sp.Text != "" {
					sb.WriteByte('[')
					sb.WriteString(sp.Text)
					sb.WriteByte(']')
				} else {
					sb.WriteString(sp.Text)
				}
			}
		}
		return sb.String()
	}
	l := joinSegs(left)
	r := joinSegs(right)
	if len(left) > 0 && len(right) > 0 {
		if alignMode == "flow" {
			return l + mainSep + r
		}
		gap := rowMinGap
		if gap < 1 {
			gap = 1
		}
		return l + strings.Repeat(" ", gap) + r
	}
	return l + r
}

func rowEffectiveWidth(left, right []SegmentNode, mainSep, alignMode string, rowMinGap int, ascii bool) int {
	leftW := segmentsVisibleWidth(left, mainSep, ascii)
	rightW := segmentsVisibleWidth(right, mainSep, ascii)
	sumW := leftW + rightW
	if len(left) > 0 && len(right) > 0 {
		if alignMode == "flow" {
			sumW += MeasureVisibleWidth(mainSep)
		} else {
			sumW += rowMinGap
		}
	}
	plainW := MeasureVisibleWidth(rowPlainText(left, right, mainSep, alignMode, rowMinGap, ascii))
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

func hasQuotaSegmentNode(left, right []SegmentNode) bool {
	return hasSegmentNode(left, right, "quota") ||
		hasSegmentNode(left, right, "quota:primary") ||
		hasSegmentNode(left, right, "quota:secondary")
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
