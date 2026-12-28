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
	state               hud.CanonicalState
	profile             config.Profile
	theme               config.ThemeSpec
	thresholds          config.ThresholdsSpec
	sep                 string
	narrow              bool
	ascii               bool
	effectivePathMaxLen int
	degrade             degradeState
	tr                  Translator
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
	case "quota", "quota:primary":
		return renderQuota(rc)
	case "quota:secondary", "sandbox":
		return SegmentNode{}, false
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

	switch strings.ToLower(st.State) {
	case "working":
		spans = append(spans, Span{
			Kind: SpanBadge,
			Text: rc.icon("⚙", "*") + " " + rc.hudLabel("hud.status.working", "WORKING"),
			Role: RoleAccent,
			Bold: true,
		})
	case "ready":
		spans = append(spans, Span{
			Kind: SpanBadge,
			Text: rc.icon("●", "o") + " " + rc.hudLabel("hud.status.ready", "READY"),
			Role: RoleOK,
			Bold: true,
		})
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
		if st.ActiveThinking {
			spans = append(spans, Span{
				Kind: SpanBadge,
				Text: rc.icon("⚙", "*") + " " + rc.hudLabel("hud.status.working", "WORKING"),
				Role: RoleAccent,
				Bold: true,
			})
		} else if st.OutputStyle != "" && !strings.EqualFold(st.OutputStyle, "default") {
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

	if !rc.degrade.stripDetails {
		var extras []string
		if st.CycleMode != "" {
			extras = append(extras, strings.ToUpper(st.CycleMode))
		}
		if st.VimMode != "" {
			extras = append(extras, "["+st.VimMode+"]")
		}
		if len(extras) > 0 {
			if len(spans) > 0 {
				spans = append(spans, Span{Kind: SpanText, Text: " "})
			}
			spans = append(spans, Span{
				Kind: SpanText,
				Text: strings.Join(extras, " "),
				Role: RoleMuted,
			})
		}
	} else if len(spans) == 0 && st.VimMode != "" {
		spans = append(spans, Span{Kind: SpanBadge, Text: "[" + st.VimMode + "]", Role: RoleMuted, Capsule: rc.theme.Capsule})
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
	if !rc.degrade.stripDetails {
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
			text += " [" + m.RouteTag + "]"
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
	node := formatMetricEx(rc.state.Context, spec, rc.degrade.compactBars, rc.degrade.stripDetails, rc.ascii)
	role := thresholdColor(effectiveRatioPct(rc.state.Context), rc.thresholds.Context)
	if rc.state.Context.UsedUnknown && !rc.state.Context.HasPct {
		role = RoleMuted
	}

	spans := []Span{{
		Kind: SpanText,
		Text: rc.hudLabel("hud.ctx", "ctx") + " ",
		Role: RoleMuted,
	}}
	spans = append(spans, node.ApplyRole(role)...)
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

func renderQuota(rc renderCtx) (SegmentNode, bool) {
	if len(rc.state.Quotas) == 0 {
		return SegmentNode{}, false
	}
	spec := rc.profile.MetricSpecFor("quota")
	sep := rc.sep

	buckets := groupQuotasByFamily(rc.state.Quotas, rc)
	useCompactBar := rc.degrade.compactBars
	if !useCompactBar && len(buckets) >= 3 && (rc.profile.Metrics.Modules == nil || rc.profile.Metrics.Modules["quota"].BarWidth <= 0) {
		// Use compact 5-cell bars when rendering 3+ quota buckets (e.g. Agy Gemini + 3P pairs) unless barWidth was explicitly customized.
		useCompactBar = true
	}

	var spans []Span
	prevFamily := ""
	for i, q := range buckets {
		fam, win := quotaFamilyAndWindow(q, rc)
		sameFamily := i > 0 && fam == prevFamily

		if i > 0 {
			if sameFamily {
				spans = append(spans, Span{Kind: SpanText, Text: " / ", Role: RoleSeparator})
			} else {
				spans = append(spans, Span{Kind: SpanText, Text: sep, Role: RoleSeparator})
			}
		}

		if fam != "" && !sameFamily {
			spans = append(spans, Span{Kind: SpanText, Text: fam + " ", Role: RoleAccent})
		}
		spans = append(spans, Span{Kind: SpanText, Text: win + " ", Role: RoleMuted})
		role := thresholdColor(effectiveRatioPct(q.Ratio), rc.thresholds.Quota)

		qSpec := spec
		if (i == 0 && rc.degrade.quotaPrimaryPercentOnly) || (i > 0 && (rc.degrade.compactBars || rc.degrade.quotaPrimaryPercentOnly)) {
			// Primary bucket drops bar only in L5b; secondary buckets drop bar in L3/narrow.
			qSpec.BarStyle = "none"
			qSpec.ValueFormat = "percent"
		}
		node := formatMetricEx(q.Ratio, qSpec, useCompactBar, rc.degrade.stripDetails, rc.ascii)
		spans = append(spans, node.ApplyRole(role)...)

		if !rc.degrade.stripDetails {
			resetStr := q.ResetText
			if resetStr == "" && q.ResetInSec > 0 {
				resetStr = formatDurationShort(q.ResetInSec)
			}
			if resetStr != "" {
				spans = append(spans, Span{Kind: SpanText, Text: " (" + resetStr + ")", Role: RoleMuted})
			}
		}
		prevFamily = fam
	}
	return SegmentNode{ID: "quota", Spans: spans}, true
}

func quotaFamilyAndWindow(q hud.QuotaBucket, rc renderCtx) (family string, window string) {
	low := strings.ToLower(strings.TrimSpace(q.ID))
	norm := strings.ReplaceAll(low, "_", "-")
	q5h := rc.hudLabel("hud.q5h", "5h")
	q7d := rc.hudLabel("hud.q7d", "7d")
	switch {
	case strings.Contains(norm, "gemini") && strings.Contains(norm, "5h"):
		return "Gemini", q5h
	case strings.Contains(norm, "gemini") && (strings.Contains(norm, "weekly") || strings.Contains(norm, "7d")):
		return "Gemini", q7d
	case strings.Contains(norm, "3p") && strings.Contains(norm, "5h"):
		return "3P", q5h
	case strings.Contains(norm, "3p") && (strings.Contains(norm, "weekly") || strings.Contains(norm, "7d")):
		return "3P", q7d
	case low == "5h" || low == "five_hour":
		return "", q5h
	case low == "7d" || low == "seven_day":
		return "", q7d
	default:
		if q.Label != "" {
			return "", q.Label
		}
		return "", q.ID
	}
}

func groupQuotasByFamily(in []hud.QuotaBucket, rc renderCtx) []hud.QuotaBucket {
	hasFamily := false
	for _, q := range in {
		if fam, _ := quotaFamilyAndWindow(q, rc); fam != "" {
			hasFamily = true
			break
		}
	}
	if !hasFamily {
		return in
	}
	var gemini5h, gemini7d, third5h, third7d, rest []hud.QuotaBucket
	for _, q := range in {
		low := strings.ReplaceAll(strings.ToLower(strings.TrimSpace(q.ID)), "_", "-")
		switch {
		case strings.Contains(low, "gemini") && strings.Contains(low, "5h"):
			gemini5h = append(gemini5h, q)
		case strings.Contains(low, "gemini") && (strings.Contains(low, "weekly") || strings.Contains(low, "7d")):
			gemini7d = append(gemini7d, q)
		case strings.Contains(low, "3p") && strings.Contains(low, "5h"):
			third5h = append(third5h, q)
		case strings.Contains(low, "3p") && (strings.Contains(low, "weekly") || strings.Contains(low, "7d")):
			third7d = append(third7d, q)
		default:
			rest = append(rest, q)
		}
	}
	out := make([]hud.QuotaBucket, 0, len(in))
	out = append(out, gemini5h...)
	out = append(out, gemini7d...)
	out = append(out, third5h...)
	out = append(out, third7d...)
	out = append(out, rest...)
	return out
}

func renderCache(rc renderCtx) (SegmentNode, bool) {
	if rc.state.Tokens == nil || rc.state.Tokens.CacheRatio == nil {
		return SegmentNode{}, false
	}
	spec := rc.profile.MetricSpecFor("cache")
	useCompactBar := rc.degrade.compactBars
	// Default cache bar uses compact 5-cell width unless explicitly overridden on metrics.modules.cache.
	if !useCompactBar && (rc.profile.Metrics.Modules == nil || rc.profile.Metrics.Modules["cache"].BarWidth <= 0) {
		useCompactBar = true
	}
	node := formatMetricEx(*rc.state.Tokens.CacheRatio, spec, useCompactBar, rc.degrade.stripDetails, rc.ascii)
	spans := []Span{{Kind: SpanText, Text: rc.hudLabel("hud.cache", "cache") + " ", Role: RoleMuted}}
	spans = append(spans, node.ApplyRole(RoleOK)...)
	return SegmentNode{ID: "cache", Spans: spans}, true
}

func renderTokens(rc renderCtx) (SegmentNode, bool) {
	if rc.state.Tokens == nil {
		return SegmentNode{}, false
	}
	tok := rc.state.Tokens
	spans := []Span{
		{Kind: SpanText, Text: rc.hudLabel("hud.tok", "tok") + " ", Role: RoleMuted},
		{Kind: SpanText, Text: FormatCompactCount(tok.Total), Role: RoleNumber, Bold: true},
	}
	if !rc.degrade.stripDetails && (tok.Input > 0 || tok.Output > 0) {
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

func formatTTFTDuration(ms int64) string {
	if ms >= 1000 {
		return fmt.Sprintf("%.1fs", float64(ms)/1000.0)
	}
	return fmt.Sprintf("%dms", ms)
}

func renderSpeed(rc renderCtx) (SegmentNode, bool) {
	sp := rc.state.Speed
	if sp == nil {
		if rc.state.Tokens == nil || rc.state.Tokens.SpeedTokSec <= 0 {
			return SegmentNode{}, false
		}
		return SegmentNode{
			ID: "speed",
			Spans: []Span{{
				Kind: SpanText,
				Text: fmt.Sprintf("%.0f tok/s", math.Round(rc.state.Tokens.SpeedTokSec)),
				Role: RoleAccent,
			}},
		}, true
	}

	hasCurrent := sp.CurrentTokSec > 0 && !math.IsNaN(sp.CurrentTokSec) && !math.IsInf(sp.CurrentTokSec, 0)
	hasTTFT := sp.TTFTMs > 0 && sp.TTFTProvenance != "" && sp.TTFTProvenance != hud.SpeedProvenanceUnavailable
	hasAvg := sp.SampleCount >= 2 && sp.SessionAvgTokSec > 0 && !math.IsNaN(sp.SessionAvgTokSec) && !math.IsInf(sp.SessionAvgTokSec, 0)

	if !hasCurrent && !hasTTFT && !hasAvg {
		return SegmentNode{}, false
	}

	formatRate := func(tokSec float64, prov hud.SpeedProvenance) string {
		prefix := ""
		if prov == hud.SpeedProvenanceEstimated {
			prefix = "~"
		}
		return fmt.Sprintf("%s%.0f tok/s", prefix, math.Round(tokSec))
	}

	// Narrow or stripped details mode: show ONLY the primary rate (omit TTFT and avg).
	if rc.degrade.stripDetails {
		var text string
		switch {
		case hasCurrent:
			text = formatRate(sp.CurrentTokSec, sp.CurrentProvenance)
		case hasAvg:
			text = fmt.Sprintf("avg %.0f tok/s", math.Round(sp.SessionAvgTokSec))
		default:
			prefix := ""
			if sp.TTFTProvenance == hud.SpeedProvenanceEstimated {
				prefix = "~"
			}
			text = "TTFT " + prefix + formatTTFTDuration(sp.TTFTMs)
		}
		return SegmentNode{
			ID: "speed",
			Spans: []Span{{
				Kind: SpanText,
				Text: text,
				Role: RoleAccent,
			}},
		}, true
	}

	// Wide mode: combine rate, TTFT (when available), and session avg (when SampleCount >= 2).
	dotSep := rc.icon(" · ", " . ")
	var spans []Span
	appendPart := func(text string, role ColorRole) {
		if len(spans) > 0 {
			spans = append(spans, Span{Kind: SpanText, Text: dotSep, Role: RoleMuted})
		}
		spans = append(spans, Span{Kind: SpanText, Text: text, Role: role})
	}

	if hasCurrent {
		appendPart(formatRate(sp.CurrentTokSec, sp.CurrentProvenance), RoleAccent)
	}
	if hasTTFT {
		prefix := ""
		if sp.TTFTProvenance == hud.SpeedProvenanceEstimated {
			prefix = "~"
		}
		appendPart("TTFT "+prefix+formatTTFTDuration(sp.TTFTMs), RoleMuted)
	}
	if hasAvg {
		if hasCurrent {
			appendPart(fmt.Sprintf("avg %.0f", math.Round(sp.SessionAvgTokSec)), RoleMuted)
		} else {
			appendPart(fmt.Sprintf("avg %.0f tok/s", math.Round(sp.SessionAvgTokSec)), RoleAccent)
		}
	}

	return SegmentNode{ID: "speed", Spans: spans}, true
}

func renderCost(rc renderCtx) (SegmentNode, bool) {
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
	if !rc.degrade.stripDetails {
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
				Text: " (" + strings.Join(parts, ", ") + ")",
				Role: RoleMuted,
			})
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

	limit := 3
	if rc.degrade.stripDetails {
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
				if rc.degrade.stripDetails {
					label = TruncateVisible(tool.Target, 18, rc.icon("…", "."))
				} else {
					label = fmt.Sprintf("%s(%s)", dispName, target)
				}
			}
			if !rc.degrade.stripDetails && tool.DurationMs > 0 {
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
	if !rc.degrade.stripDetails && len(a.Roles) > 0 {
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
	if !rc.degrade.stripDetails && t.Background > 0 {
		spans = append(spans, Span{Kind: SpanText, Text: fmt.Sprintf(" bg:%d", t.Background), Role: RoleMuted})
	}
	if !rc.degrade.stripDetails && t.ArtifactCount > 0 {
		spans = append(spans, Span{Kind: SpanText, Text: fmt.Sprintf(" art:%d", t.ArtifactCount), Role: RoleMuted})
	}
	return SegmentNode{ID: "tasks", Spans: spans}, true
}

func renderMCP(rc renderCtx) (SegmentNode, bool) {
	m := rc.state.MCP
	retentionMs := int64(rc.profile.ActivityRetentionSecValue()) * 1000
	nowMs := rc.state.NowUnixMs

	visibleMCPErrs := 0
	anyMCPErrChip := false
	for _, tool := range rc.state.Tools {
		if (tool.IsMCP || strings.EqualFold(tool.Category, "mcp")) && tool.HasError {
			anyMCPErrChip = true
			if isCompletedChipVisible(tool, nowMs, retentionMs) {
				visibleMCPErrs++
			}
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

	if m == nil {
		return SegmentNode{}, false
	}
	// Only show live direct MCP error count when no activity/transcript error history is tracking it
	// (so expired historical MCP errors never permanently lock the MCP segment red).
	if m.ErrorCount > 0 && rc.state.Activity == nil && !anyMCPErrChip {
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

func renderEnvironment(rc renderCtx) (SegmentNode, bool) {
	e := rc.state.Env
	if e == nil || (!e.SandboxKnown && e.RuleFiles == 0 && e.HookCount == 0) {
		return SegmentNode{}, false
	}
	var spans []Span
	if e.SandboxKnown {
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
