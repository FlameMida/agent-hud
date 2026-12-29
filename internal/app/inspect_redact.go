package app

import (
	"fmt"
	"sort"
	"strings"

	"github.com/FlameMida/agent-hud/internal/domain/hud"
	"github.com/FlameMida/agent-hud/internal/domain/layout"
	"github.com/FlameMida/agent-hud/internal/port"
)

// RedactErrorText masks credentials, emails, tokens, and agy-<12hex> scopes from external error text.
func RedactErrorText(s string) string {
	return layout.RedactText(s)
}

// RedactErrorString masks sensitive tokens from err.Error().
func RedactErrorString(err error) string {
	if err == nil {
		return ""
	}
	return RedactErrorText(err.Error())
}

// RedactSessionSummaries returns a defensively redacted copy of cached session summaries.
func RedactSessionSummaries(in []port.SessionSummary) []port.SessionSummary {
	if len(in) == 0 {
		return in
	}
	out := make([]port.SessionSummary, len(in))
	for i, s := range in {
		cp := s
		cp.HostID = layout.RedactText(cp.HostID)
		cp.SessionID = layout.RedactText(cp.SessionID)
		cp.CWD = layout.RedactText(cp.CWD)
		cp.Model = layout.RedactText(cp.Model)
		out[i] = cp
	}
	return out
}

// RedactExternalDTO defensively redacts EVERY external-facing string, scope key, session summary,
// and ModelUsage display copy inside an InspectReport before returning it to JSON/--plain/TUI.
// Must be called ONLY AFTER internal EvaluateTelemetryReadOnly / CostResolver finishes so internal
// pricing model keys never collide due to redaction.
func RedactExternalDTO(report *port.InspectReport) {
	if report == nil {
		return
	}
	// Capture any internal-only AccountEmailHash before clearing it so stray copies in any text are also stripped.
	var rawEmailHash string
	if report.State.Session != nil {
		rawEmailHash = strings.TrimSpace(report.State.Session.AccountEmailHash)
	}
	redactStr := func(s string) string {
		if s == "" {
			return ""
		}
		if rawEmailHash != "" {
			s = strings.ReplaceAll(s, rawEmailHash, "***")
			if len(rawEmailHash) >= 12 {
				s = strings.ReplaceAll(s, rawEmailHash[:12], "***")
			}
		}
		return layout.RedactText(s)
	}

	report.HostID = redactStr(report.HostID)
	report.SessionID = redactStr(report.SessionID)
	report.CWD = redactStr(report.CWD)
	report.Sessions = RedactSessionSummaries(report.Sessions)

	// Redact & mask quota snapshots (masking agy-<12hex> scopes and all bucket labels/reset text).
	if len(report.Quotas) > 0 {
		masked := maskScopedQuotaSnapshots(report.Quotas)
		for i := range masked {
			masked[i].ScopeKey = redactStr(masked[i].ScopeKey)
			if len(masked[i].Quotas) > 0 {
				qb := make([]hud.QuotaBucket, len(masked[i].Quotas))
				copy(qb, masked[i].Quotas)
				for j := range qb {
					qb[j].ID = redactStr(qb[j].ID)
					qb[j].Label = redactStr(qb[j].Label)
					qb[j].ResetText = redactStr(qb[j].ResetText)
					qb[j].Ratio.LeftText = redactStr(qb[j].Ratio.LeftText)
				}
				masked[i].Quotas = qb
			}
		}
		report.Quotas = masked
	}

	// Clone & redact CanonicalState completely so cached snapshots are never mutated.
	st := cloneCanonicalState(report.State)
	st.HostID = redactStr(st.HostID)
	st.GatewayHost = ""
	st.Status.State = redactStr(st.Status.State)
	st.Status.CycleMode = redactStr(st.Status.CycleMode)
	st.Status.VimMode = redactStr(st.Status.VimMode)
	st.Status.OutputStyle = redactStr(st.Status.OutputStyle)

	st.Model.ID = redactStr(st.Model.ID)
	st.Model.DisplayName = redactStr(st.Model.DisplayName)
	st.Model.Provider = redactStr(st.Model.Provider)
	st.Model.Effort = redactStr(st.Model.Effort)
	st.Model.Thinking = redactStr(st.Model.Thinking)
	st.Model.RouteTag = redactStr(st.Model.RouteTag)

	st.Context.LeftText = redactStr(st.Context.LeftText)
	st.Context.Unit = redactStr(st.Context.Unit)

	st.Workspace.CWD = redactStr(st.Workspace.CWD)
	st.Workspace.ProjectName = redactStr(st.Workspace.ProjectName)
	st.Workspace.ProjectDir = redactStr(st.Workspace.ProjectDir)
	st.Workspace.TranscriptPath = redactStr(st.Workspace.TranscriptPath)
	st.Workspace.SessionID = redactStr(st.Workspace.SessionID)
	st.Workspace.ConversationID = redactStr(st.Workspace.ConversationID)

	if st.ContextDiagnostics != nil {
		d := hud.CloneContextDiagnostics(st.ContextDiagnostics)
		d.BudgetMode = redactStr(d.BudgetMode)
		d.PhysicalLimitSource = redactStr(d.PhysicalLimitSource)
		d.EffectiveLimitSource = redactStr(d.EffectiveLimitSource)
		d.OverrideRaw = redactStr(d.OverrideRaw)
		d.ReconcileState = redactStr(d.ReconcileState)
		if d.Orchestrator != nil {
			d.Orchestrator.ActiveRole = redactStr(d.Orchestrator.ActiveRole)
		}
		if d.TokenBreakdown != nil {
			d.TokenBreakdown.Source = redactStr(d.TokenBreakdown.Source)
		}
		if d.Evidence != nil {
			d.Evidence.ModelID = redactStr(d.Evidence.ModelID)
			d.Evidence.HostLimitSource = redactStr(d.Evidence.HostLimitSource)
			d.Evidence.RolloutModel = redactStr(d.Evidence.RolloutModel)
			d.Evidence.RolloutPrefixFullSHA256 = redactStr(d.Evidence.RolloutPrefixFullSHA256)
			if d.Evidence.Hints != nil {
				d.Evidence.Hints.AgyOverrideRaw = redactStr(d.Evidence.Hints.AgyOverrideRaw)
				d.Evidence.Hints.ClaudeExplicitSource = redactStr(d.Evidence.Hints.ClaudeExplicitSource)
				d.Evidence.Hints.ClaudeVersion = redactStr(d.Evidence.Hints.ClaudeVersion)
			}
		}
		st.ContextDiagnostics = d
	}

	for i := range st.Quotas {
		st.Quotas[i].ID = redactStr(st.Quotas[i].ID)
		st.Quotas[i].Label = redactStr(st.Quotas[i].Label)
		st.Quotas[i].ResetText = redactStr(st.Quotas[i].ResetText)
		st.Quotas[i].Ratio.LeftText = redactStr(st.Quotas[i].Ratio.LeftText)
	}

	if st.Git != nil {
		st.Git.Branch = redactStr(st.Git.Branch)
		st.Git.Tag = redactStr(st.Git.Tag)
	}

	// Build deterministic redacted display copy of ModelUsage, disambiguating any display key collisions.
	if len(st.ModelUsage) > 0 {
		rawKeys := make([]string, 0, len(st.ModelUsage))
		for k := range st.ModelUsage {
			rawKeys = append(rawKeys, k)
		}
		sort.Strings(rawKeys)

		redactedUsage := make(map[string]hud.ModelTokenUsage, len(st.ModelUsage))
		for _, k := range rawKeys {
			rk := redactStr(k)
			if rk == "" {
				rk = "unknown"
			}
			displayKey := rk
			if _, exists := redactedUsage[displayKey]; exists {
				for suffix := 2; ; suffix++ {
					cand := fmt.Sprintf("%s#%d", rk, suffix)
					if _, clash := redactedUsage[cand]; !clash {
						displayKey = cand
						break
					}
				}
			}
			redactedUsage[displayKey] = st.ModelUsage[k]
		}
		st.ModelUsage = redactedUsage
	}

	for i := range st.Tools {
		st.Tools[i].ID = redactStr(layout.EnsureInternalToolCallIDSanitized(st.Tools[i].ID))
		st.Tools[i].Name = redactStr(st.Tools[i].Name)
		st.Tools[i].Target = redactStr(st.Tools[i].Target)
	}

	if st.MCP != nil {
		redactMCPList := func(in []string) []string {
			if len(in) == 0 {
				return nil
			}
			out := make([]string, 0, len(in))
			seen := make(map[string]struct{}, len(in))
			for _, raw := range in {
				s := layout.RedactMCPServerName(redactStr(raw))
				if s == "" || strings.EqualFold(s, "agent-hud") {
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
		st.MCP.UsedServers = redactMCPList(st.MCP.UsedServers)
		st.MCP.ConfiguredServers = redactMCPList(st.MCP.ConfiguredServers)
	}

	if st.Agents != nil {
		for i := range st.Agents.Roles {
			st.Agents.Roles[i] = redactStr(st.Agents.Roles[i])
		}
		for i := range st.Agents.Items {
			st.Agents.Items[i].Role = redactStr(st.Agents.Items[i].Role)
		}
	}

	if st.Tasks != nil {
		for i := range st.Tasks.Items {
			st.Tasks.Items[i].Text = redactStr(st.Tasks.Items[i].Text)
		}
	}

	if st.Session != nil {
		st.Session.Title = redactStr(st.Session.Title)
		st.Session.HostVersion = redactStr(st.Session.HostVersion)
		st.Session.PlanTier = redactStr(st.Session.PlanTier)
		st.Session.AccountEmailHash = ""
	}

	if len(st.Custom) > 0 {
		rawKeys := make([]string, 0, len(st.Custom))
		for k := range st.Custom {
			rawKeys = append(rawKeys, k)
		}
		sort.Strings(rawKeys)
		redactedCustom := make(map[string]string, len(st.Custom))
		for _, k := range rawKeys {
			redactedCustom[redactStr(k)] = redactStr(st.Custom[k])
		}
		st.Custom = redactedCustom
	}

	report.State = st
}
