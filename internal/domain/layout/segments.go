package layout

import (
	"fmt"
	"math"
	"strings"

	"github.com/FlameMida/agent-hud/internal/domain/config"
	"github.com/FlameMida/agent-hud/internal/domain/hud"
)

type degradeState struct {
	pathBudget              int  // >0 overrides effectivePathMaxLen during L1 compression
	gitCompact              bool // L2: compact git branch*
	compactBars             bool // L3: min(wide, narrow) bars & secondary quota percent-only
	stripDetails            bool // L4: strip secondary parens/suffixes/reset/TTFT/avg/Today/Week/(+N)
	quotaPrimaryPercentOnly bool // L5b: primary quota bucket percent-only to protect Row2 speed
	contextPercentOnly      bool // L5c: strip context bar to percent-only during core allocation
	rowMinGap               int  // per-row minimum gap in between mode
}

type renderCtx struct {
	state                 hud.CanonicalState
	profile               config.Profile
	theme                 config.ThemeSpec
	thresholds            config.ThresholdsSpec
	sep                   string
	narrow                bool
	tiny                  bool
	ascii                 bool
	hasDeclaredSandbox    bool
	effectivePathMaxLen   int
	compactGroups         map[string]string
	tokensShortOnly       bool
	speedShort            bool
	costCompact           bool
	quotaForcePercentOnly bool
	quotaOmitReset        bool
	quotaFirstOnly        bool
	sharedQuotaLock       bool
	quotaAlign            *quotaAlignSpec
	degrade               degradeState
	tr                    Translator
}

func (rc renderCtx) hudLabel(key, fallback string) string {
	if rc.tr == nil {
		return fallback
	}
	val := rc.tr.HUD(rc.profile.Locale, rc.profile.HUDLocale, key, nil)
	if val == "" || val == key {
		return fallback
	}
	return val
}

func (rc renderCtx) icon(unicode, ascii string) string {
	if rc.ascii {
		return ascii
	}
	return unicode
}

func renderSegment(id string, rc renderCtx) (SegmentNode, bool) {
	if strings.HasPrefix(id, "custom:") {
		return renderCustomSegment(strings.TrimPrefix(id, "custom:"), rc)
	}
	switch id {
	case "status":
		return renderStatus(rc)
	case "model":
		return renderModel(rc)
	case "context":
		return renderContext(rc)
	case "project":
		return renderProject(rc)
	case "git":
		return renderGit(rc)
	case "quota", "quota:primary", "quota:secondary":
		return renderQuotaSlot(id, rc)
	case "sandbox":
		return renderSandbox(rc)
	case "cache":
		return renderCache(rc)
	case "tokens":
		return renderTokens(rc)
	case "speed":
		return renderSpeed(rc)
	case "cost":
		return renderCost(rc)
	case "duration":
		return renderDuration(rc)
	case "tools":
		return renderTools(rc)
	case "agents":
		return renderAgents(rc)
	case "tasks":
		return renderTasks(rc)
	case "mcp":
		return renderMCP(rc)
	case "environment":
		return renderEnvironment(rc)
	case "memory":
		return renderMemory(rc)
	case "session":
		return renderSession(rc)
	default:
		return SegmentNode{}, false
	}
}

func renderStatus(rc renderCtx) (SegmentNode, bool) {
	st := rc.state.Status
	var spans []Span

	switch strings.ToLower(strings.TrimSpace(st.State)) {
	case "confirm":
		lbl := rc.hudLabel("hud.status.confirm", "CONFIRM")
		if st.PendingCount > 0 {
			lbl = fmt.Sprintf("%s (+%d)", lbl, st.PendingCount)
		}
		spans = append(spans, Span{
			Kind: SpanBadge,
			Text: rc.icon("⚠", "!") + " " + lbl,
			Role: RoleWarn,
			Bold: true,
		})
	default:
		if st.OutputStyle != "" && !strings.EqualFold(st.OutputStyle, "default") {
			spans = append(spans, Span{
				Kind: SpanBadge,
				Text: st.OutputStyle,
				Role: RoleAccent,
			})
		}
	}

	if rc.theme.Capsule && len(spans) > 0 {
		spans[0].Capsule = true
	}

	if st.VimMode != "" {
		if len(spans) == 0 {
			spans = append(spans, Span{
				Kind:    SpanBadge,
				Text:    "[" + st.VimMode + "]",
				Role:    RoleMuted,
				Capsule: rc.theme.Capsule,
			})
		} else if !rc.degrade.stripDetails && !rc.tiny {
			spans = append(spans, Span{Kind: SpanText, Text: " "})
			spans = append(spans, Span{
				Kind: SpanText,
				Text: "[" + st.VimMode + "]",
				Role: RoleMuted,
			})
		}
	}

	if len(spans) == 0 {
		return SegmentNode{}, false
	}
	return SegmentNode{ID: "status", Spans: spans}, true
}

func renderModel(rc renderCtx) (SegmentNode, bool) {
	m := rc.state.Model
	name := EnsureInternalModelSanitized(m.DisplayName, "model")
	if name == "" {
		name = EnsureInternalModelSanitized(m.ID, "model")
	}
	if name == "" {
		name = "model:--"
	}
	text := name
	if !rc.degrade.stripDetails && !rc.tiny {
		eff := ""
		if st, tok := hud.ResolveEffortToken(m.Effort); st == hud.EffortSet {
			eff = tok
		} else if st == hud.EffortUnset && !m.ExplicitEffortDisabled {
			if tst, ttok := hud.ResolveEffortToken(m.Thinking); tst == hud.EffortSet {
				eff = ttok
			}
		}
		if eff != "" && !strings.Contains(strings.ToLower(text), "("+strings.ToLower(eff)+")") {
			text += " (" + eff + ")"
		}
		if m.FastMode {
			text += " [FAST]"
		} else if m.RouteTag != "" {
			if rt := RedactText(m.RouteTag); rt != "" {
				text += " [" + rt + "]"
			}
		}
	}
	return SegmentNode{
		ID: "model",
		Spans: []Span{{
			Kind:    SpanText,
			Text:    text,
			Role:    RoleModel,
			Bold:    true,
			Capsule: rc.theme.Capsule,
		}},
	}, true
}

func renderContext(rc renderCtx) (SegmentNode, bool) {
	spec := rc.profile.MetricSpecFor("context")
	if rc.degrade.contextPercentOnly {
		spec.BarStyle = "none"
		spec.ValueFormat = "percent"
	}
	compactBars := rc.narrow || rc.degrade.compactBars
	if rc.tiny && spec.BarStyle != "none" {
		if spec.NarrowBarWidth <= 0 || spec.NarrowBarWidth > 4 {
			spec.NarrowBarWidth = 4
		}
		if spec.BarWidth <= 0 || spec.BarWidth > 4 {
			spec.BarWidth = 4
		}
	}
	node := formatMetricEx(rc.state.Context, spec, compactBars, rc.degrade.stripDetails || rc.tiny, rc.ascii)
	role := thresholdColor(effectiveRatioPct(rc.state.Context), rc.thresholds.Context)
	if rc.state.Context.UsedUnknown && !rc.state.Context.HasPct {
		role = RoleMuted
	}

	spans := []Span{{
		Kind: SpanText,
		Text: rc.hudLabel("hud.ctx", "ctx") + " ",
		Role: RoleMuted,
	}}
	colored := node.ApplyRole(role)
	for idx := range colored {
		if colored[idx].Kind == SpanText && colored[idx].Role == role {
			colored[idx].Bold = true
		}
	}
	spans = append(spans, colored...)
	return SegmentNode{ID: "context", Spans: spans}, true
}

func renderProject(rc renderCtx) (SegmentNode, bool) {
	ws := rc.state.Workspace
	rawPath := ws.ProjectDir
	if rawPath == "" {
		rawPath = ws.CWD
	}
	if rawPath == "" {
		rawPath = ws.ProjectName
	}
	if rawPath == "" {
		return SegmentNode{}, false
	}

	pathSpec := rc.profile.EffectivePathSpec()
	limit := rc.effectivePathMaxLen
	if limit <= 0 {
		limit = rc.profile.EffectivePathMaxLength()
	}
	if rc.degrade.pathBudget > 0 {
		limit = rc.degrade.pathBudget
	}
	display, sensitive := FormatSmartPath(rawPath, ws.HomeDir, pathSpec, limit, rc.ascii)
	if display == "" {
		return SegmentNode{}, false
	}

	sp := Span{
		Kind: SpanText,
		Text: display,
		Role: RoleProject,
	}
	if !sensitive {
		linkTarget := ws.ProjectDir
		if linkTarget == "" {
			linkTarget = ws.CWD
		}
		if rawURL, ok := buildRawFileURL(linkTarget); ok {
			sp.Kind = SpanLink
			sp.URL = rawURL
		}
	}
	spans := []Span{sp}
	if !rc.degrade.stripDetails && ws.ExtraDirCount > 0 {
		spans = append(spans, Span{
			Kind: SpanText,
			Text: fmt.Sprintf(" (+%d)", ws.ExtraDirCount),
			Role: RoleMuted,
		})
	}
	return SegmentNode{ID: "project", Spans: spans}, true
}

func buildRawFileURL(rawPath string) (string, bool) {
	if rawPath == "" {
		return "", false
	}
	for i := 0; i < len(rawPath); i++ {
		if rawPath[i] < 0x20 || rawPath[i] == 0x7f {
			return "", false
		}
	}
	p := parseCrossPlatformPath(rawPath)
	switch p.kind {
	case pathPOSIX:
		return "file://" + rawPath, true
	case pathWinDrive:
		if len(rawPath) < 3 || (rawPath[2] != '\\' && rawPath[2] != '/') {
			return "", false
		}
		return "file:///" + strings.ReplaceAll(rawPath, `\`, "/"), true
	case pathUNC:
		norm := strings.ReplaceAll(rawPath, `\`, "/")
		return "file://" + strings.TrimPrefix(norm, "//"), true
	default:
		return "", false
	}
}

func renderGit(rc renderCtx) (SegmentNode, bool) {
	g := rc.state.Git
	if g == nil || (g.Branch == "" && g.Tag == "") {
		return SegmentNode{}, false
	}
	ref := g.Branch
	if ref == "" {
		ref = g.Tag
	}
	prefix := rc.icon("⎇ ", "git:")

	if rc.degrade.gitCompact {
		maxLen := 20
		if rc.narrow {
			maxLen = 11
		}
		shortRef := TruncateVisible(ref, maxLen, rc.icon("…", "."))
		if g.Dirty || g.Staged > 0 || g.Modified > 0 || g.Deleted > 0 || g.Untracked > 0 {
			shortRef += "*"
		}
		return SegmentNode{
			ID: "git",
			Spans: []Span{{
				Kind: SpanText,
				Text: prefix + shortRef,
				Role: RoleGit,
			}},
		}, true
	}

	var badges []string
	if g.Staged > 0 {
		badges = append(badges, fmt.Sprintf("+%d", g.Staged))
	}
	if g.Modified > 0 {
		badges = append(badges, fmt.Sprintf("!%d", g.Modified))
	}
	if g.Deleted > 0 {
		badges = append(badges, fmt.Sprintf("%s%d", rc.icon("✘", "x"), g.Deleted))
	}
	if g.Untracked > 0 {
		badges = append(badges, fmt.Sprintf("?%d", g.Untracked))
	}
	if g.Ahead > 0 {
		badges = append(badges, fmt.Sprintf("%s%d", rc.icon("↑", "^"), g.Ahead))
	}
	if g.Behind > 0 {
		badges = append(badges, fmt.Sprintf("%s%d", rc.icon("↓", "v"), g.Behind))
	}
	if g.Stashed > 0 {
		badges = append(badges, fmt.Sprintf("$%d", g.Stashed))
	}

	mainText := prefix + ref
	if len(badges) > 0 {
		mainText += " [" + strings.Join(badges, " ") + "]"
	}
	spans := []Span{{Kind: SpanText, Text: mainText, Role: RoleGit}}

	if g.AddedLines > 0 {
		spans = append(spans, Span{Kind: SpanText, Text: fmt.Sprintf(" +%d", g.AddedLines), Role: RoleOK})
	}
	if g.DelLines > 0 {
		spans = append(spans, Span{Kind: SpanText, Text: fmt.Sprintf(" -%d", g.DelLines), Role: RoleCritical})
	}
	if g.IsWorktree {
		spans = append(spans, Span{Kind: SpanBadge, Text: " wt", Role: RoleMuted})
	}
	if g.PRNumber > 0 {
		spans = append(spans, Span{Kind: SpanBadge, Text: fmt.Sprintf(" PR#%d", g.PRNumber), Role: RoleAccent})
	}

	return SegmentNode{ID: "git", Spans: spans}, true
}

type quotaAlignSpec struct {
	famW   int
	winW   map[string]int
	valW   map[string]int
	resetW map[string]int
}

func splitQuotaTokens(raw string) []string {
	return strings.FieldsFunc(strings.ToLower(strings.TrimSpace(raw)), func(r rune) bool {
		return r == '-' || r == '_' || r == '/' || r == ':' || r == '.' || r == ' ' || r == '\t'
	})
}

func quotaHasToken(tokens []string, want string) bool {
	for _, tok := range tokens {
		if tok == want {
			return true
		}
	}
	return false
}

func quotaHasAdjTokens(tokens []string, a, b string) bool {
	for i := 0; i+1 < len(tokens); i++ {
		if tokens[i] == a && tokens[i+1] == b {
			return true
		}
	}
	return false
}

func isStd5hTokens(tokens []string) bool {
	return quotaHasToken(tokens, "5h") || quotaHasAdjTokens(tokens, "five", "hour")
}

func isStd7dTokens(tokens []string) bool {
	return quotaHasToken(tokens, "7d") || quotaHasToken(tokens, "weekly") || quotaHasToken(tokens, "week") || quotaHasAdjTokens(tokens, "seven", "day")
}

func stripFamilyPrefixWindow(raw, famTok string) string {
	trimmed := strings.TrimSpace(raw)
	low := strings.ToLower(trimmed)
	for _, sep := range []string{"-", "_", "/", ":", " "} {
		prefix := famTok + sep
		if strings.HasPrefix(low, prefix) && len(trimmed) > len(prefix) {
			return strings.TrimSpace(trimmed[len(prefix):])
		}
	}
	return trimmed
}

func classifyQuotaBucket(q hud.QuotaBucket, rc renderCtx) (family string, windowSlot string, displayWindow string) {
	rawID := strings.TrimSpace(q.ID)
	rawLabel := strings.TrimSpace(q.Label)
	tokens := splitQuotaTokens(rawID)
	q5h := rc.hudLabel("hud.q5h", "5h")
	q7d := rc.hudLabel("hud.q7d", "7d")

	isGemini := quotaHasToken(tokens, "gemini")
	is3P := quotaHasToken(tokens, "3p") || quotaHasToken(tokens, "thirdparty") || quotaHasAdjTokens(tokens, "third", "party")
	is5h := isStd5hTokens(tokens)
	is7d := isStd7dTokens(tokens)

	switch {
	case isGemini && is5h:
		return "Gemini", "5h", q5h
	case isGemini && is7d:
		return "Gemini", "7d", q7d
	case isGemini:
		win := rawLabel
		if win == "" || strings.EqualFold(win, rawID) {
			win = stripFamilyPrefixWindow(rawID, "gemini")
		}
		return "Gemini", strings.ToLower(win), win
	case is3P && is5h:
		return "3P", "5h", q5h
	case is3P && is7d:
		return "3P", "7d", q7d
	case is3P:
		win := rawLabel
		if win == "" || strings.EqualFold(win, rawID) {
			win = stripFamilyPrefixWindow(rawID, "3p")
		}
		return "3P", strings.ToLower(win), win
	case is5h && (len(tokens) == 1 || (len(tokens) == 2 && quotaHasAdjTokens(tokens, "five", "hour"))):
		return "", "5h", q5h
	case is7d && (len(tokens) == 1 || (len(tokens) == 2 && quotaHasAdjTokens(tokens, "seven", "day"))):
		return "", "7d", q7d
	default:
		win := rawLabel
		if win == "" {
			win = rawID
		}
		return "", strings.ToLower(win), win
	}
}

func splitQuotaFamilies(in []hud.QuotaBucket, rc renderCtx) [][]hud.QuotaBucket {
	if len(in) == 0 {
		return nil
	}
	hasFamily := false
	for _, q := range in {
		if fam, _, _ := classifyQuotaBucket(q, rc); fam != "" {
			hasFamily = true
			break
		}
	}
	if !hasFamily {
		return [][]hud.QuotaBucket{in}
	}
	var gemini5h, gemini7d, geminiOther []hud.QuotaBucket
	var third5h, third7d, thirdOther []hud.QuotaBucket
	var rest []hud.QuotaBucket
	for _, q := range in {
		fam, slot, _ := classifyQuotaBucket(q, rc)
		switch fam {
		case "Gemini":
			switch slot {
			case "5h":
				gemini5h = append(gemini5h, q)
			case "7d":
				gemini7d = append(gemini7d, q)
			default:
				geminiOther = append(geminiOther, q)
			}
		case "3P":
			switch slot {
			case "5h":
				third5h = append(third5h, q)
			case "7d":
				third7d = append(third7d, q)
			default:
				thirdOther = append(thirdOther, q)
			}
		default:
			rest = append(rest, q)
		}
	}
	var fams [][]hud.QuotaBucket
	gem := append(append(gemini5h, gemini7d...), geminiOther...)
	tp := append(append(third5h, third7d...), thirdOther...)
	if len(gem) > 0 {
		fams = append(fams, gem)
	}
	if len(tp) > 0 {
		fams = append(fams, tp)
	}
	if len(rest) > 0 {
		if len(fams) == 0 {
			fams = append(fams, rest)
		} else {
			fams[0] = append(fams[0], rest...)
		}
	}
	return fams
}

func resolveQuotaMetricSpec(bucketsLen int, rc renderCtx) (config.MetricDisplaySpec, bool) {
	spec := rc.profile.MetricSpecFor("quota")
	explicitQuotaBarW := rc.profile.Metrics.Modules != nil && rc.profile.Metrics.Modules["quota"].BarWidth > 0
	if !explicitQuotaBarW {
		targetMax := 5
		if rc.narrow {
			targetMax = 4
		}
		if spec.BarWidth <= 0 || spec.BarWidth > targetMax {
			spec.BarWidth = targetMax
		}
		if spec.NarrowBarWidth <= 0 || spec.NarrowBarWidth > targetMax {
			spec.NarrowBarWidth = targetMax
		}
	}
	useCompactBar := rc.narrow || rc.degrade.compactBars
	if !useCompactBar && bucketsLen >= 3 && !explicitQuotaBarW {
		useCompactBar = true
	}
	return spec, useCompactBar
}

func resolveQuotaResetText(q hud.QuotaBucket, omitReset bool) string {
	if omitReset {
		return ""
	}
	resetStr := strings.TrimSpace(q.ResetText)
	if resetStr == "" && q.ResetInSec > 0 {
		resetStr = formatQuotaReset(q.ResetInSec)
	}
	return resetStr
}

func computeQuotaAlignSpec(fams [][]hud.QuotaBucket, rc renderCtx) *quotaAlignSpec {
	if len(fams) < 2 {
		return nil
	}
	align := &quotaAlignSpec{
		winW:   make(map[string]int),
		valW:   make(map[string]int),
		resetW: make(map[string]int),
	}
	omitReset := rc.quotaOmitReset || (!rc.sharedQuotaLock && (rc.degrade.stripDetails || rc.tiny))
	for _, famBuckets := range fams[:2] {
		spec, useCompactBar := resolveQuotaMetricSpec(len(famBuckets), rc)
		for i, q := range famBuckets {
			fam, slotKey, win := classifyQuotaBucket(q, rc)
			if fw := MeasureVisibleWidth(fam); fw > align.famW {
				align.famW = fw
			}
			if ww := MeasureVisibleWidth(win); ww > align.winW[slotKey] {
				align.winW[slotKey] = ww
			}
			qSpec := spec
			if rc.quotaForcePercentOnly || (!rc.sharedQuotaLock && (rc.tiny || (i == 0 && rc.degrade.quotaPrimaryPercentOnly) || (i > 0 && (rc.degrade.compactBars || rc.degrade.quotaPrimaryPercentOnly)))) {
				qSpec.BarStyle = "none"
				qSpec.ValueFormat = "percent"
			}
			node := formatMetricEx(q.Ratio, qSpec, useCompactBar, omitReset, rc.ascii)
			valTxt := strings.TrimSpace(node.ValueText)
			if vw := MeasureVisibleWidth(valTxt); vw > align.valW[slotKey] {
				align.valW[slotKey] = vw
			}
			resetStr := resolveQuotaResetText(q, omitReset)
			if rw := MeasureVisibleWidth(resetStr); rw > align.resetW[slotKey] {
				align.resetW[slotKey] = rw
			}
		}
	}
	return align
}

func padLeftVisible(s string, targetCols int) string {
	w := MeasureVisibleWidth(s)
	if w >= targetCols {
		return s
	}
	return strings.Repeat(" ", targetCols-w) + s
}

func padRightVisible(s string, targetCols int) string {
	w := MeasureVisibleWidth(s)
	if w >= targetCols {
		return s
	}
	return s + strings.Repeat(" ", targetCols-w)
}

func renderQuotaSlot(slot string, rc renderCtx) (SegmentNode, bool) {
	if len(rc.state.Quotas) == 0 {
		return SegmentNode{}, false
	}
	if slot == "quota" {
		return renderQuotaBuckets("quota", groupQuotasByFamily(rc.state.Quotas, rc), rc)
	}
	fams := splitQuotaFamilies(rc.state.Quotas, rc)
	switch slot {
	case "quota:primary":
		if len(fams) == 0 {
			return SegmentNode{}, false
		}
		return renderQuotaBuckets("quota:primary", fams[0], rc)
	case "quota:secondary":
		if len(fams) < 2 {
			return SegmentNode{}, false
		}
		return renderQuotaBuckets("quota:secondary", fams[1], rc)
	default:
		return SegmentNode{}, false
	}
}

func renderQuotaBuckets(segID string, buckets []hud.QuotaBucket, rc renderCtx) (SegmentNode, bool) {
	if len(buckets) == 0 {
		return SegmentNode{}, false
	}
	if rc.quotaFirstOnly && len(buckets) > 1 {
		buckets = buckets[:1]
	}

	spec, useCompactBar := resolveQuotaMetricSpec(len(buckets), rc)
	omitReset := rc.quotaOmitReset || (!rc.sharedQuotaLock && (rc.degrade.stripDetails || rc.tiny))
	align := rc.quotaAlign

	sep := rc.sep
	var spans []Span
	prevFamily := ""
	for i, q := range buckets {
		isLast := i == len(buckets)-1
		fam, slotKey, win := classifyQuotaBucket(q, rc)
		sameFamily := i > 0 && fam == prevFamily

		if i > 0 {
			if sameFamily {
				spans = append(spans, Span{Kind: SpanText, Text: "  ", Role: RoleSeparator})
			} else {
				spans = append(spans, Span{Kind: SpanText, Text: sep, Role: RoleSeparator})
			}
		}

		if fam != "" && !sameFamily {
			famGap := "  "
			if rc.narrow {
				famGap = " "
			}
			famTxt := fam
			if align != nil && align.famW > 0 {
				famTxt = padLeftVisible(famTxt, align.famW)
			}
			spans = append(spans, Span{Kind: SpanText, Text: famTxt + famGap, Role: RoleAccent, Bold: true})
		}

		winTxt := win
		if align != nil && align.winW[slotKey] > 0 {
			winTxt = padRightVisible(winTxt, align.winW[slotKey])
		}
		spans = append(spans, Span{Kind: SpanText, Text: winTxt + " ", Role: RoleMuted})
		role := thresholdColor(effectiveRatioPct(q.Ratio), rc.thresholds.Quota)

		qSpec := spec
		if rc.quotaForcePercentOnly || (!rc.sharedQuotaLock && (rc.tiny || (i == 0 && rc.degrade.quotaPrimaryPercentOnly) || (i > 0 && (rc.degrade.compactBars || rc.degrade.quotaPrimaryPercentOnly)))) {
			qSpec.BarStyle = "none"
			qSpec.ValueFormat = "percent"
		}
		node := formatMetricEx(q.Ratio, qSpec, useCompactBar, omitReset, rc.ascii)
		colored := node.ApplyRole(role)
		for idx := range colored {
			if colored[idx].Kind == SpanText && colored[idx].Role == role {
				valTxt := strings.TrimSpace(colored[idx].Text)
				if align != nil && align.valW[slotKey] > 0 {
					valTxt = padLeftVisible(valTxt, align.valW[slotKey])
				}
				colored[idx].Text = valTxt
				colored[idx].Bold = true
			}
		}
		spans = append(spans, colored...)

		resetStr := resolveQuotaResetText(q, omitReset)
		if resetStr != "" {
			if align != nil && align.resetW[slotKey] > 0 {
				if isLast {
					// Last item: left-pad reset so both rows align flush on the right edge with zero trailing spaces.
					resetStr = padLeftVisible(resetStr, align.resetW[slotKey])
				} else {
					// Non-last item: right-pad reset so subsequent bucket column aligns vertically.
					resetStr = padRightVisible(resetStr, align.resetW[slotKey])
				}
			}
			spans = append(spans, Span{Kind: SpanText, Text: " " + resetStr, Role: RoleMuted})
		} else if !isLast && align != nil && align.resetW[slotKey] > 0 {
			// Missing reset on non-last bucket only: pad internal column so following bucket aligns (never trailing).
			spans = append(spans, Span{Kind: SpanText, Text: strings.Repeat(" ", 1+align.resetW[slotKey]), Role: RoleMuted})
		}
		prevFamily = fam
	}
	return SegmentNode{ID: segID, Spans: spans}, true
}

func quotaFamilyAndWindow(q hud.QuotaBucket, rc renderCtx) (family string, window string) {
	fam, _, win := classifyQuotaBucket(q, rc)
	return fam, win
}

func groupQuotasByFamily(in []hud.QuotaBucket, rc renderCtx) []hud.QuotaBucket {
	fams := splitQuotaFamilies(in, rc)
	if len(fams) <= 1 {
		return in
	}
	out := make([]hud.QuotaBucket, 0, len(in))
	for _, f := range fams {
		out = append(out, f...)
	}
	return out
}

func renderCache(rc renderCtx) (SegmentNode, bool) {
	if rc.state.Tokens == nil || rc.state.Tokens.CacheRatio == nil {
		return SegmentNode{}, false
	}
	spec := rc.profile.MetricSpecFor("cache")
	explicitBarStyle := rc.profile.Metrics.Modules != nil && strings.TrimSpace(rc.profile.Metrics.Modules["cache"].BarStyle) != ""
	if !explicitBarStyle {
		spec.BarStyle = "none"
	}
	useCompactBar := rc.narrow || rc.degrade.compactBars
	// Default cache bar (when explicitly enabled) uses compact 5-cell width unless overridden.
	if !useCompactBar && (rc.profile.Metrics.Modules == nil || rc.profile.Metrics.Modules["cache"].BarWidth <= 0) {
		useCompactBar = true
	}
	node := formatMetricEx(*rc.state.Tokens.CacheRatio, spec, useCompactBar, rc.degrade.stripDetails || rc.tiny, rc.ascii)
	spans := []Span{{Kind: SpanText, Text: rc.hudLabel("hud.cache", "cache") + " ", Role: RoleMuted}}
	spans = append(spans, node.ApplyRole(RoleOK)...)
	return SegmentNode{ID: "cache", Spans: spans}, true
}

func renderTokens(rc renderCtx) (SegmentNode, bool) {
	if rc.state.Tokens == nil {
		return SegmentNode{}, false
	}
	tok := rc.state.Tokens
	if tok.Total == 0 && tok.Input == 0 && tok.Output == 0 {
		return SegmentNode{}, false
	}
	spans := []Span{
		{Kind: SpanText, Text: FormatCompactCount(tok.Total), Role: RoleNumber, Bold: true},
	}
	if !rc.tokensShortOnly && !rc.degrade.stripDetails && !rc.tiny && (tok.Input > 0 || tok.Output > 0) {
		up := rc.icon("↑", "^")
		down := rc.icon("↓", "v")
		spans = append(spans, Span{
			Kind: SpanText,
			Text: fmt.Sprintf(" (%s%s %s%s)", FormatCompactCount(tok.Input), up, FormatCompactCount(tok.Output), down),
			Role: RoleMuted,
		})
	}
	return SegmentNode{ID: "tokens", Spans: spans}, true
}

func renderSpeed(rc renderCtx) (SegmentNode, bool) {
	bolt := rc.icon("⚡ ", "")
	shortMode := rc.speedShort || rc.tiny || rc.degrade.stripDetails

	sp := rc.state.Speed
	if sp == nil {
		if rc.state.Tokens == nil || rc.state.Tokens.SpeedTokSec <= 0 {
			return SegmentNode{}, false
		}
		rate := math.Round(rc.state.Tokens.SpeedTokSec)
		text := fmt.Sprintf("%s%.0f tok/s", bolt, rate)
		if shortMode {
			text = fmt.Sprintf("%s%.0f/s", bolt, rate)
		}
		return SegmentNode{
			ID:    "speed",
			Spans: []Span{{Kind: SpanText, Text: text, Role: RoleAccent}},
		}, true
	}

	hasCurrent := sp.CurrentTokSec > 0 && !math.IsNaN(sp.CurrentTokSec) && !math.IsInf(sp.CurrentTokSec, 0)
	hasAvg := sp.SampleCount >= 2 && sp.SessionAvgTokSec > 0 && !math.IsNaN(sp.SessionAvgTokSec) && !math.IsInf(sp.SessionAvgTokSec, 0)

	// HUD never displays TTFT (preserved in InspectService).
	if !hasCurrent && !hasAvg {
		return SegmentNode{}, false
	}

	formatRate := func(tokSec float64, prov hud.SpeedProvenance, compact bool) string {
		prefix := ""
		if prov == hud.SpeedProvenanceEstimated {
			prefix = "~"
		}
		if compact {
			return fmt.Sprintf("%s%s%.0f/s", bolt, prefix, math.Round(tokSec))
		}
		return fmt.Sprintf("%s%s%.0f tok/s", bolt, prefix, math.Round(tokSec))
	}

	if shortMode {
		var text string
		if hasCurrent {
			text = formatRate(sp.CurrentTokSec, sp.CurrentProvenance, true)
		} else {
			text = fmt.Sprintf("%savg %.0f/s", bolt, math.Round(sp.SessionAvgTokSec))
		}
		return SegmentNode{
			ID:    "speed",
			Spans: []Span{{Kind: SpanText, Text: text, Role: RoleAccent}},
		}, true
	}

	dotSep := rc.icon(" · ", " . ")
	var spans []Span
	if hasCurrent {
		spans = append(spans, Span{Kind: SpanText, Text: formatRate(sp.CurrentTokSec, sp.CurrentProvenance, false), Role: RoleAccent})
		if hasAvg {
			spans = append(spans, Span{Kind: SpanText, Text: dotSep, Role: RoleMuted})
			spans = append(spans, Span{Kind: SpanText, Text: fmt.Sprintf("avg %.0f", math.Round(sp.SessionAvgTokSec)), Role: RoleMuted})
		}
	} else {
		spans = append(spans, Span{Kind: SpanText, Text: fmt.Sprintf("%savg %.0f tok/s", bolt, math.Round(sp.SessionAvgTokSec)), Role: RoleAccent})
	}

	return SegmentNode{ID: "speed", Spans: spans}, true
}

func renderCost(rc renderCtx) (SegmentNode, bool) {
	if !rc.profile.CostEnabled() {
		return SegmentNode{}, false
	}
	c := rc.state.Cost
	if c == nil || !c.HasSession {
		return SegmentNode{}, false
	}
	role := RoleWarn
	if c.SessionUSD >= 5.0 {
		role = RoleCritical
	}
	moneyText := formatMoney(c.SessionUSD, rc.profile.Cost)
	if c.Estimated {
		moneyText = "~" + moneyText
	}
	spans := []Span{{
		Kind: SpanText,
		Text: moneyText,
		Role: role,
		Bold: true,
	}}
	if !rc.degrade.stripDetails && !rc.tiny {
		if rc.narrow || rc.costCompact {
			if rc.profile.ShowDailyEnabled() && c.HasToday {
				spans = append(spans, Span{
					Kind: SpanText,
					Text: "/" + formatMoney(c.TodayUSD, rc.profile.Cost),
					Role: RoleMuted,
				})
			} else if rc.profile.ShowWeeklyEnabled() && c.HasWeek {
				spans = append(spans, Span{
					Kind: SpanText,
					Text: "/" + formatMoney(c.WeekUSD, rc.profile.Cost),
					Role: RoleMuted,
				})
			}
		} else {
			dotSep := rc.icon(" · ", " . ")
			var parts []string
			if rc.profile.ShowDailyEnabled() && c.HasToday {
				parts = append(parts, rc.hudLabel("hud.today", "Today")+" "+formatMoney(c.TodayUSD, rc.profile.Cost))
			}
			if rc.profile.ShowWeeklyEnabled() && c.HasWeek {
				parts = append(parts, rc.hudLabel("hud.week", "Week")+" "+formatMoney(c.WeekUSD, rc.profile.Cost))
			}
			if len(parts) > 0 {
				spans = append(spans, Span{
					Kind: SpanText,
					Text: dotSep + strings.Join(parts, dotSep),
					Role: RoleMuted,
				})
			}
		}
	}
	return SegmentNode{ID: "cost", Spans: spans}, true
}

func formatMoney(usd float64, spec config.CostSpec) string {
	rate := spec.FXRateCNY
	if rate <= 0 {
		rate = 7.2
	}
	switch spec.Currency {
	case "¥", "CNY", "cny":
		return fmt.Sprintf("¥%.2f", usd*rate)
	case "both":
		return fmt.Sprintf("$%.2f/¥%.2f", usd, usd*rate)
	default:
		return fmt.Sprintf("$%.2f", usd)
	}
}

func renderDuration(rc renderCtx) (SegmentNode, bool) {
	text, ok := formatSessionDuration(rc.state.DurationSec)
	if !ok {
		return SegmentNode{}, false
	}
	return SegmentNode{
		ID: "duration",
		Spans: []Span{{
			Kind: SpanText,
			Text: text,
			Role: RoleMuted,
		}},
	}, true
}

func formatSessionDuration(sec int64) (string, bool) {
	if sec <= 0 {
		return "", false
	}
	if sec < 60 {
		return fmt.Sprintf("%ds", sec), true
	}
	return formatDurationShort(sec), true
}

func formatQuotaReset(sec int64) string {
	if sec <= 0 {
		return ""
	}
	if sec < 60 {
		return "<1m"
	}
	if sec >= 86400 {
		days := sec / 86400
		hrs := (sec % 86400) / 3600
		if hrs > 0 {
			return fmt.Sprintf("%dd%dh", days, hrs)
		}
		return fmt.Sprintf("%dd", days)
	}
	hrs := sec / 3600
	mins := (sec % 3600) / 60
	if hrs > 0 {
		if mins > 0 {
			return fmt.Sprintf("%dh%02dm", hrs, mins)
		}
		return fmt.Sprintf("%dh", hrs)
	}
	return fmt.Sprintf("%dm", mins)
}

func formatDurationShort(sec int64) string {
	if sec < 60 {
		return "0m"
	}
	if sec >= 86400 {
		days := sec / 86400
		return fmt.Sprintf("%dd", days)
	}
	hrs := sec / 3600
	mins := (sec % 3600) / 60
	if hrs > 0 {
		return fmt.Sprintf("%dh%02dm", hrs, mins)
	}
	return fmt.Sprintf("%dm", mins)
}

func isCompletedChipVisible(tool hud.ToolChip, nowMs, retentionMs int64) bool {
	if tool.Running {
		return true
	}
	// Strictly require NowUnixMs > 0, CompletedAtUnixMs > 0, and retentionMs > 0 (zero exemption for CompletedAtUnixMs == 0).
	if retentionMs <= 0 || nowMs <= 0 || tool.CompletedAtUnixMs <= 0 {
		return false
	}
	return nowMs-tool.CompletedAtUnixMs < retentionMs
}

func formatChipDisplayName(tool hud.ToolChip) string {
	name := strings.TrimSpace(tool.Name)
	if strings.EqualFold(strings.TrimSpace(tool.Category), "agent") {
		if name == "" {
			return "agent"
		}
		if !strings.HasPrefix(strings.ToLower(name), "agent:") {
			return "agent:" + name
		}
	}
	return name
}

func renderTools(rc renderCtx) (SegmentNode, bool) {
	retentionMs := int64(rc.profile.ActivityRetentionSecValue()) * 1000
	nowMs := rc.state.NowUnixMs

	var runningChips []hud.ToolChip
	var completedChips []hud.ToolChip
	for _, tool := range rc.state.Tools {
		if tool.Running {
			runningChips = append(runningChips, tool)
		} else if isCompletedChipVisible(tool, nowMs, retentionMs) {
			completedChips = append(completedChips, tool)
		}
	}

	compactTools := rc.narrow || rc.degrade.stripDetails
	limit := 3
	if compactTools {
		limit = 1
	}
	var visible []hud.ToolChip
	for _, t := range runningChips {
		if len(visible) >= limit {
			break
		}
		visible = append(visible, t)
	}
	if rem := limit - len(visible); rem > 0 && len(completedChips) > 0 {
		start := 0
		if len(completedChips) > rem {
			start = len(completedChips) - rem
		}
		visible = append(visible, completedChips[start:]...)
	}

	var counterParts []string
	if a := rc.state.Activity; a != nil {
		mul := rc.icon("×", "x")
		if a.ToolsCompleted > 0 {
			counterParts = append(counterParts, fmt.Sprintf("tools%s%d", mul, a.ToolsCompleted))
		}
		if a.MCPCompleted > 0 {
			counterParts = append(counterParts, fmt.Sprintf("mcp%s%d", mul, a.MCPCompleted))
		}
		if a.AgentsCompleted > 0 {
			counterParts = append(counterParts, fmt.Sprintf("agents%s%d", mul, a.AgentsCompleted))
		}
	}

	if len(visible) == 0 && len(counterParts) == 0 {
		return SegmentNode{}, false
	}

	dotSep := rc.icon(" · ", " . ")
	var spans []Span
	for i, tool := range visible {
		if i > 0 {
			spans = append(spans, Span{Kind: SpanText, Text: dotSep, Role: RoleMuted})
		}
		dispName := formatChipDisplayName(tool)
		if tool.Running {
			role := RoleAccent
			if tool.HasError {
				role = RoleCritical
			}
			label := dispName
			if tool.Target != "" {
				target := TruncateVisible(tool.Target, 24, rc.icon("…", "."))
				if compactTools {
					label = TruncateVisible(tool.Target, 18, rc.icon("…", "."))
				} else {
					label = fmt.Sprintf("%s(%s)", dispName, target)
				}
			}
			if !compactTools && tool.DurationMs > 0 {
				label += fmt.Sprintf(" %.1fs", float64(tool.DurationMs)/1000.0)
			}
			spans = append(spans, Span{
				Kind: SpanBadge,
				Text: rc.icon("▸", ">") + " " + label,
				Role: role,
			})
		} else {
			role := RoleOK
			prefix := rc.icon("✓", "ok")
			if tool.HasError {
				role = RoleCritical
				prefix = rc.icon("⚠", "!")
			}
			label := dispName
			if tool.Count > 1 {
				label += fmt.Sprintf(" %s%d", rc.icon("×", "x"), tool.Count)
			}
			spans = append(spans, Span{
				Kind: SpanBadge,
				Text: prefix + " " + label,
				Role: role,
			})
		}
	}

	if len(counterParts) > 0 {
		if len(spans) > 0 {
			spans = append(spans, Span{Kind: SpanText, Text: dotSep, Role: RoleMuted})
		}
		spans = append(spans, Span{
			Kind: SpanText,
			Text: strings.Join(counterParts, dotSep),
			Role: RoleMuted,
		})
	}

	return SegmentNode{ID: "tools", Spans: spans}, true
}

func renderAgents(rc renderCtx) (SegmentNode, bool) {
	a := rc.state.Agents
	if a == nil || a.Running <= 0 {
		return SegmentNode{}, false
	}
	spans := []Span{
		{Kind: SpanText, Text: rc.hudLabel("hud.agents", "agents") + " ", Role: RoleMuted},
		{Kind: SpanText, Text: fmt.Sprintf("%d/%d", a.Running, a.Total), Role: RoleNumber, Bold: true},
	}
	if !rc.narrow && !rc.degrade.stripDetails && len(a.Roles) > 0 {
		spans = append(spans, Span{
			Kind: SpanText,
			Text: " (" + strings.Join(a.Roles, ", ") + ")",
			Role: RoleMuted,
		})
	}
	return SegmentNode{ID: "agents", Spans: spans}, true
}

func renderTasks(rc renderCtx) (SegmentNode, bool) {
	t := rc.state.Tasks
	if t == nil || (t.Total == 0 && t.Background == 0 && t.ArtifactCount == 0) {
		return SegmentNode{}, false
	}
	spans := []Span{
		{Kind: SpanText, Text: rc.hudLabel("hud.tasks", "tasks") + " ", Role: RoleMuted},
		{Kind: SpanText, Text: fmt.Sprintf("%d/%d", t.Done, t.Total), Role: RoleNumber, Bold: true},
	}
	if !rc.narrow && !rc.degrade.stripDetails && t.Background > 0 {
		spans = append(spans, Span{Kind: SpanText, Text: fmt.Sprintf(" bg:%d", t.Background), Role: RoleMuted})
	}
	if !rc.narrow && !rc.degrade.stripDetails && t.ArtifactCount > 0 {
		spans = append(spans, Span{Kind: SpanText, Text: fmt.Sprintf(" art:%d", t.ArtifactCount), Role: RoleMuted})
	}
	return SegmentNode{ID: "tasks", Spans: spans}, true
}

func isMCPToolChip(tool hud.ToolChip) bool {
	if tool.IsMCP || strings.EqualFold(strings.TrimSpace(tool.Category), "mcp") {
		return true
	}
	low := strings.ToLower(strings.TrimSpace(tool.Name))
	return strings.HasPrefix(low, "mcp:") || strings.HasPrefix(low, "mcp__") || strings.HasPrefix(low, "mcp_") || low == "call_mcp_tool"
}

// extractMCPServerName extracts and redacts the MCP server name from a tool chip or display name
// BEFORE any display truncation.
func extractMCPServerName(rawName string) string {
	name := strings.TrimSpace(rawName)
	if name == "" {
		return ""
	}
	low := strings.ToLower(name)
	var srv string
	switch {
	case strings.HasPrefix(low, "mcp:"):
		srv = name[4:]
	case strings.HasPrefix(low, "mcp__"):
		rest := name[5:]
		if idx := strings.Index(rest, "__"); idx > 0 {
			srv = rest[:idx]
		} else {
			srv = rest
		}
	case strings.HasPrefix(low, "mcp_") && len(name) > 4:
		rest := name[4:]
		if idx := strings.IndexByte(rest, '_'); idx > 0 {
			srv = rest[:idx]
		} else {
			srv = rest
		}
	case low == "mcp" || low == "call_mcp_tool":
		return ""
	default:
		srv = name
	}
	return RedactMCPServerName(srv)
}

func formatMCPNames(names []string, maxItems, maxEachCols int, ellipsis string) string {
	if len(names) == 0 || maxItems <= 0 {
		return ""
	}
	limit := maxItems
	if limit > len(names) {
		limit = len(names)
	}
	shown := make([]string, 0, limit)
	for i := 0; i < limit; i++ {
		shown = append(shown, TruncateVisible(names[i], maxEachCols, ellipsis))
	}
	rem := len(names) - limit
	if rem > 0 {
		return fmt.Sprintf("%s +%d", strings.Join(shown, ", "), rem)
	}
	return strings.Join(shown, ", ")
}

func dedupRedactedMCPNames(raw []string, filterSelf bool) []string {
	if len(raw) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(raw))
	out := make([]string, 0, len(raw))
	for _, item := range raw {
		s := RedactMCPServerName(item)
		if s == "" {
			continue
		}
		if filterSelf && strings.EqualFold(s, "agent-hud") {
			continue
		}
		if _, dup := seen[s]; dup {
			continue
		}
		seen[s] = struct{}{}
		out = append(out, s)
	}
	return out
}

func renderMCP(rc renderCtx) (SegmentNode, bool) {
	m := rc.state.MCP
	retentionMs := int64(rc.profile.ActivityRetentionSecValue()) * 1000
	nowMs := rc.state.NowUnixMs
	ellipsis := rc.icon("…", ".")

	maxItems := 2
	if rc.narrow || rc.tiny {
		maxItems = 1
	}
	maxEach := 16
	if rc.tiny {
		maxEach = 10
	} else if rc.narrow {
		maxEach = 12
	}

	type errEntry struct {
		srv string
		ts  int64
		ord int
	}
	var errEntries []errEntry
	visibleMCPErrs := 0
	anyMCPErrChip := false
	var activeRaw []string

	for i, tool := range rc.state.Tools {
		if !isMCPToolChip(tool) {
			continue
		}
		if tool.HasError {
			anyMCPErrChip = true
			if isCompletedChipVisible(tool, nowMs, retentionMs) {
				visibleMCPErrs++
				if srv := extractMCPServerName(tool.Name); srv != "" {
					errEntries = append(errEntries, errEntry{srv: srv, ts: tool.CompletedAtUnixMs, ord: i})
				}
			}
		}
		if tool.Running {
			if srv := extractMCPServerName(tool.Name); srv != "" {
				activeRaw = append(activeRaw, srv)
			}
		}
	}

	// Priority 1: Visible MCP error within activityRetentionSec (newest first).
	if len(errEntries) > 0 {
		// Stable newest-first sort by CompletedAtUnixMs desc, breaking ties by later slice index.
		for i := 1; i < len(errEntries); i++ {
			for j := i; j > 0; j-- {
				a, b := errEntries[j-1], errEntries[j]
				if b.ts > a.ts || (b.ts == a.ts && b.ord > a.ord) {
					errEntries[j-1], errEntries[j] = b, a
				} else {
					break
				}
			}
		}
		errRaw := make([]string, 0, len(errEntries))
		for _, e := range errEntries {
			errRaw = append(errRaw, e.srv)
		}
		errNames := dedupRedactedMCPNames(errRaw, false)
		if len(errNames) > 0 {
			label := formatMCPNames(errNames, 1, maxEach, ellipsis)
			return SegmentNode{
				ID: "mcp",
				Spans: []Span{{
					Kind: SpanBadge,
					Text: fmt.Sprintf("%s mcp:%s err", rc.icon("⚠", "!"), label),
					Role: RoleCritical,
					Bold: true,
				}},
			}, true
		}
	}
	if visibleMCPErrs > 0 {
		return SegmentNode{
			ID: "mcp",
			Spans: []Span{{
				Kind: SpanBadge,
				Text: fmt.Sprintf("%s mcp:%d err", rc.icon("⚠", "!"), visibleMCPErrs),
				Role: RoleCritical,
				Bold: true,
			}},
		}, true
	}
	// Legacy direct error count fallback when no activity/tool error history tracks expiry.
	if m != nil && m.ErrorCount > 0 && rc.state.Activity == nil && !anyMCPErrChip {
		return SegmentNode{
			ID: "mcp",
			Spans: []Span{{
				Kind: SpanBadge,
				Text: fmt.Sprintf("%s mcp:%d err", rc.icon("⚠", "!"), m.ErrorCount),
				Role: RoleCritical,
				Bold: true,
			}},
		}, true
	}

	// Priority 2: Actively running MCP server right now.
	if activeNames := dedupRedactedMCPNames(activeRaw, false); len(activeNames) > 0 {
		label := formatMCPNames(activeNames, maxItems, maxEach, ellipsis)
		return SegmentNode{
			ID: "mcp",
			Spans: []Span{{
				Kind: SpanBadge,
				Text: fmt.Sprintf("%s mcp:%s", rc.icon("▸", ">"), label),
				Role: RoleAccent,
				Bold: true,
			}},
		}, true
	}

	if m == nil {
		return SegmentNode{}, false
	}

	// Priority 3: Recently used MCP servers in this session.
	if usedNames := dedupRedactedMCPNames(m.UsedServers, true); len(usedNames) > 0 {
		label := formatMCPNames(usedNames, maxItems, maxEach, ellipsis)
		return SegmentNode{
			ID: "mcp",
			Spans: []Span{
				{Kind: SpanText, Text: "mcp:", Role: RoleMuted},
				{Kind: SpanText, Text: label, Role: RoleNumber},
			},
		}, true
	}

	// Priority 4: Configured MCP servers (.mcp.json / pi.getMcpServers).
	if cfgNames := dedupRedactedMCPNames(m.ConfiguredServers, true); len(cfgNames) > 0 {
		label := formatMCPNames(cfgNames, maxItems, maxEach, ellipsis)
		return SegmentNode{
			ID: "mcp",
			Spans: []Span{{
				Kind: SpanBadge,
				Text: "mcp:" + label,
				Role: RoleMuted,
			}},
		}, true
	}

	// Priority 5: Count-only fallback when host reports count without names.
	if m.ServerCount <= 0 {
		return SegmentNode{}, false
	}
	return SegmentNode{
		ID: "mcp",
		Spans: []Span{{
			Kind: SpanBadge,
			Text: fmt.Sprintf("mcp:%d", m.ServerCount),
			Role: RoleMuted,
		}},
	}, true
}

func renderSandbox(rc renderCtx) (SegmentNode, bool) {
	e := rc.state.Env
	if e == nil || !e.SandboxKnown {
		return SegmentNode{}, false
	}
	spans := []Span{
		{Kind: SpanText, Text: rc.hudLabel("hud.sandbox", "sandbox") + " ", Role: RoleMuted},
	}
	if e.SandboxOn {
		spans = append(spans, Span{Kind: SpanBadge, Text: "ON", Role: RoleOK, Bold: true})
	} else {
		spans = append(spans, Span{Kind: SpanBadge, Text: "OFF", Role: RoleWarn, Bold: true})
	}
	return SegmentNode{ID: "sandbox", Spans: spans}, true
}

func renderEnvironment(rc renderCtx) (SegmentNode, bool) {
	e := rc.state.Env
	if e == nil {
		return SegmentNode{}, false
	}
	var spans []Span
	if !rc.hasDeclaredSandbox && e.SandboxKnown {
		spans = append(spans, Span{Kind: SpanText, Text: rc.hudLabel("hud.sandbox", "sandbox") + " ", Role: RoleMuted})
		if e.SandboxOn {
			spans = append(spans, Span{Kind: SpanBadge, Text: "ON", Role: RoleOK, Bold: true})
		} else {
			spans = append(spans, Span{Kind: SpanBadge, Text: "OFF", Role: RoleWarn, Bold: true})
		}
	}
	if e.RuleFiles > 0 {
		if len(spans) > 0 {
			spans = append(spans, Span{Kind: SpanText, Text: " "})
		}
		spans = append(spans, Span{Kind: SpanText, Text: fmt.Sprintf("rules:%d", e.RuleFiles), Role: RoleMuted})
	}
	if e.HookCount > 0 {
		if len(spans) > 0 {
			spans = append(spans, Span{Kind: SpanText, Text: " "})
		}
		spans = append(spans, Span{Kind: SpanText, Text: fmt.Sprintf("hooks:%d", e.HookCount), Role: RoleMuted})
	}
	if len(spans) == 0 {
		return SegmentNode{}, false
	}
	return SegmentNode{ID: "environment", Spans: spans}, true
}

func renderMemory(rc renderCtx) (SegmentNode, bool) {
	if rc.state.Memory == nil {
		return SegmentNode{}, false
	}
	spec := rc.profile.MetricSpecFor("memory")
	node := formatMetricEx(*rc.state.Memory, spec, rc.degrade.compactBars, rc.degrade.stripDetails, rc.ascii)
	role := thresholdColor(effectiveRatioPct(*rc.state.Memory), rc.thresholds.Memory)
	spans := []Span{{Kind: SpanText, Text: rc.hudLabel("hud.mem", "mem") + " ", Role: RoleMuted}}
	spans = append(spans, node.ApplyRole(role)...)
	return SegmentNode{ID: "memory", Spans: spans}, true
}

func renderSession(rc renderCtx) (SegmentNode, bool) {
	s := rc.state.Session
	if s == nil || (s.Title == "" && s.Compactions == 0 && s.PlanTier == "") {
		return SegmentNode{}, false
	}
	var parts []string
	if s.Title != "" {
		parts = append(parts, rc.icon("▸", ">")+" "+TruncateVisible(s.Title, 36, rc.icon("…", ".")))
	}
	if s.Compactions > 0 {
		parts = append(parts, fmt.Sprintf("compact:%d", s.Compactions))
	}
	if s.PlanTier != "" {
		parts = append(parts, s.PlanTier)
	}
	return SegmentNode{
		ID: "session",
		Spans: []Span{{
			Kind: SpanText,
			Text: strings.Join(parts, " "),
			Role: RoleMuted,
		}},
	}, true
}

func renderCustomSegment(name string, rc renderCtx) (SegmentNode, bool) {
	if rc.state.Custom == nil {
		return SegmentNode{}, false
	}
	val := strings.TrimSpace(rc.state.Custom[name])
	if val == "" {
		return SegmentNode{}, false
	}
	var spans []Span
	if spec, ok := rc.profile.CustomSegments[name]; ok && spec.Label != "" {
		spans = append(spans, Span{Kind: SpanText, Text: spec.Label + " ", Role: RoleMuted})
	}
	spans = append(spans, Span{Kind: SpanText, Text: val, Role: RoleAccent})
	return SegmentNode{ID: "custom:" + name, Spans: spans}, true
}

func effectiveRatioPct(r hud.MetricRatio) float64 {
	if r.HasPct {
		return r.UsedPct
	}
	if r.UsedUnknown {
		return 0
	}
	if r.HasLimit && r.Limit > 0 {
		return float64(r.Used) * 100.0 / float64(r.Limit)
	}
	return r.UsedPct
}

func clampMetricPct(pct float64) float64 {
	if pct < 0 || math.IsNaN(pct) || math.IsInf(pct, 0) {
		return 0
	}
	if pct > 100 {
		return 100
	}
	return pct
}

func isIntegralFloat(v float64) bool {
	return v == math.Trunc(v)
}

func thresholdColor(pct float64, pair config.ThresholdPair) ColorRole {
	p := clampMetricPct(pct)
	if isIntegralFloat(pair.Warn) && isIntegralFloat(pair.Critical) {
		p = math.Round(p)
	}
	if pair.Critical > 0 && p >= pair.Critical {
		return RoleCritical
	}
	if pair.Warn > 0 && p >= pair.Warn {
		return RoleWarn
	}
	return RoleOK
}
