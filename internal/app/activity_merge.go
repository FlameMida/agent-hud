package app

import (
	"fmt"
	"strings"

	"github.com/FlameMida/agent-hud/internal/domain/hud"
	"github.com/FlameMida/agent-hud/internal/domain/layout"
	"github.com/FlameMida/agent-hud/internal/port"
)

const (
	hookWatermarkSlackMs int64 = 5000
	maxMergedMCPServers        = 16
)

func extractMCPServerFromChipName(name string, isMCP bool, cat string) string {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return ""
	}
	low := strings.ToLower(trimmed)
	if !isMCP && !strings.EqualFold(strings.TrimSpace(cat), "mcp") &&
		!strings.HasPrefix(low, "mcp:") && !strings.HasPrefix(low, "mcp__") && !strings.HasPrefix(low, "mcp_") {
		return ""
	}
	var srv string
	switch {
	case strings.HasPrefix(low, "mcp:"):
		srv = trimmed[4:]
	case strings.HasPrefix(low, "mcp__"):
		rest := trimmed[5:]
		if idx := strings.Index(rest, "__"); idx > 0 {
			srv = rest[:idx]
		} else {
			srv = rest
		}
	case strings.HasPrefix(low, "mcp_") && len(trimmed) > 4:
		rest := trimmed[4:]
		if idx := strings.IndexByte(rest, '_'); idx > 0 {
			srv = rest[:idx]
		} else {
			srv = rest
		}
	case low == "mcp" || low == "call_mcp_tool":
		return ""
	default:
		srv = trimmed
	}
	safe := layout.RedactMCPServerName(srv)
	if safe == "" || strings.EqualFold(safe, "agent-hud") {
		return ""
	}
	return safe
}

func mergeMCPServerListBounded(primary, secondary []string, capLen int) []string {
	if len(primary) == 0 && len(secondary) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(primary)+len(secondary))
	out := make([]string, 0, min(len(primary)+len(secondary), capLen))
	add := func(list []string) {
		for _, raw := range list {
			s := layout.RedactMCPServerName(raw)
			if s == "" || strings.EqualFold(s, "agent-hud") {
				continue
			}
			if _, dup := seen[s]; dup {
				continue
			}
			seen[s] = struct{}{}
			out = append(out, s)
			if len(out) >= capLen {
				return
			}
		}
	}
	add(primary)
	if len(out) < capLen {
		add(secondary)
	}
	return out
}

func collectHookMCPUsedServers(hs *port.HookSessionState) []string {
	if hs == nil {
		return nil
	}
	var raw []string
	// Most recent first: active tools, then completed events in reverse order.
	for i := len(hs.ActiveTools) - 1; i >= 0; i-- {
		t := hs.ActiveTools[i]
		if srv := extractMCPServerFromChipName(t.Name, t.IsMCP, t.Category); srv != "" {
			raw = append(raw, srv)
		}
	}
	for i := len(hs.CompletedEvents) - 1; i >= 0; i-- {
		ev := hs.CompletedEvents[i]
		if srv := extractMCPServerFromChipName(ev.Name, ev.IsMCP, ev.Category); srv != "" {
			raw = append(raw, srv)
		}
	}
	return mergeMCPServerListBounded(raw, nil, maxMergedMCPServers)
}

// mergeHookActivity merges a fresh per-session HookSessionState into state using:
//   - Agy: Hook sidecar as the single authoritative source for tool/MCP counts & chips
//     (preserving subagent stats from Agy's .system_generated/subagents/ scan when hooks have no subagent events).
//   - Claude/Codex/other: cursor watermark event-ID deduplication so hook events whose ID is
//     in TranscriptSeenIDs OR whose CompletedAtMs <= TranscriptLastTsMs - 5000 are never double-counted.
func mergeHookActivity(state *hud.CanonicalState, hs *port.HookSessionState) {
	if state == nil || hs == nil {
		return
	}

	if hs.PendingConfirm && (state.Status.State == "" || state.Status.State == "ready" || state.Status.State == "working") {
		state.Status.State = "confirm"
		if state.Status.PendingCount == 0 {
			state.Status.PendingCount = 1
		}
	}

	if strings.EqualFold(state.HostID, "agy") {
		mergeAgyHookAuthoritative(state, hs)
		return
	}
	mergeWatermarkHookActivity(state, hs)
}

func mergeAgyHookAuthoritative(state *hud.CanonicalState, hs *port.HookSessionState) {
	agentsCompleted := hs.AgentsCompleted
	if state.Activity != nil && state.Activity.AgentsCompleted > agentsCompleted {
		agentsCompleted = state.Activity.AgentsCompleted
	}
	state.Activity = &hud.ActivitySummary{
		ToolsCompleted:  hs.ToolsCompleted,
		MCPCompleted:    hs.MCPCompleted,
		MCPErrors:       hs.MCPErrors,
		AgentsCompleted: agentsCompleted,
	}

	// Keep subagent chips from Agy's subagents directory scan when hooks haven't already emitted completed agent chips.
	var mergedTools []hud.ToolChip
	hasHookCompletedAgent := false
	for _, t := range hs.ActiveTools {
		t.ID = layout.EnsureInternalToolCallIDSanitized(t.ID)
		t.Name = layout.RedactSensitive(t.Name)
		t.Target = layout.RedactSensitive(t.Target)
		t.Running = true
		mergedTools = append(mergedTools, t)
	}
	for _, ev := range hs.CompletedEvents {
		chip := hookCompletedToChip(ev)
		if strings.EqualFold(chip.Category, "agent") {
			hasHookCompletedAgent = true
		}
		mergedTools = append(mergedTools, chip)
	}
	if !hasHookCompletedAgent {
		for _, existing := range state.Tools {
			if strings.EqualFold(existing.Category, "agent") {
				mergedTools = append(mergedTools, existing)
			}
		}
	}
	state.Tools = mergedTools

	hookUsedMCP := collectHookMCPUsedServers(hs)
	if hs.MCPErrors > 0 || len(hookUsedMCP) > 0 {
		if state.MCP == nil {
			state.MCP = &hud.MCPInfo{}
		}
		if hs.MCPErrors > state.MCP.ErrorCount {
			state.MCP.ErrorCount = hs.MCPErrors
		}
		if len(hookUsedMCP) > 0 {
			state.MCP.UsedServers = mergeMCPServerListBounded(hookUsedMCP, state.MCP.UsedServers, maxMergedMCPServers)
		}
	}

	mergeHookActiveAgents(state, hs, nil)
}

func mergeWatermarkHookActivity(state *hud.CanonicalState, hs *port.HookSessionState) {
	hasTranscriptActivity := state.Activity != nil && (state.Activity.ToolsCompleted > 0 ||
		state.Activity.MCPCompleted > 0 ||
		state.Activity.MCPErrors > 0 ||
		state.Activity.AgentsCompleted > 0 ||
		state.Activity.TranscriptLastTsMs > 0 ||
		len(state.Activity.TranscriptSeenIDs) > 0)

	seenSet := make(map[string]struct{})
	var watermarkMs int64
	if state.Activity != nil {
		for _, id := range state.Activity.TranscriptSeenIDs {
			if sid := layout.EnsureInternalToolCallIDSanitized(id); sid != "" {
				seenSet[sid] = struct{}{}
			}
		}
		if state.Activity.TranscriptLastTsMs > 0 {
			watermarkMs = state.Activity.TranscriptLastTsMs - hookWatermarkSlackMs
		}
	}

	if !hasTranscriptActivity {
		if hs.ToolsCompleted > 0 || hs.MCPCompleted > 0 || hs.MCPErrors > 0 || hs.AgentsCompleted > 0 {
			state.Activity = &hud.ActivitySummary{
				ToolsCompleted:  hs.ToolsCompleted,
				MCPCompleted:    hs.MCPCompleted,
				MCPErrors:       hs.MCPErrors,
				AgentsCompleted: hs.AgentsCompleted,
			}
		}
	} else {
		for _, ev := range hs.CompletedEvents {
			evID := layout.EnsureInternalToolCallIDSanitized(ev.ID)
			if evID != "" {
				if _, seen := seenSet[evID]; seen {
					continue
				}
			}
			if watermarkMs > 0 && ev.CompletedAtMs <= watermarkMs {
				// Evicted from transcript's 256-entry SeenCompletedIDs window but older than watermark:
				// already accounted for in transcript totals; MUST NOT double-count.
				continue
			}
			switch normalizeActivityCategory(ev.Category, ev.IsMCP) {
			case "mcp":
				state.Activity.MCPCompleted++
				if ev.HasError {
					state.Activity.MCPErrors++
				}
			case "agent":
				state.Activity.AgentsCompleted++
			default:
				state.Activity.ToolsCompleted++
			}
		}
	}

	// Merge chips:
	// 1) Filter transcript running tools tombstoned by Hook (completed/stopped in hook before transcript flush).
	// 2) Add Hook active tools not already completed in transcript.
	// 3) Add Hook completed chips not already present by ID.
	var tombstones map[string]int64
	if len(hs.Tombstones) > 0 {
		tombstones = make(map[string]int64, len(hs.Tombstones))
		for k, ts := range hs.Tombstones {
			if sk := layout.EnsureInternalToolCallIDSanitized(k); sk != "" && ts > tombstones[sk] {
				tombstones[sk] = ts
			}
		}
	}
	existingCompletedIDs := make(map[string]struct{}, len(state.Tools))
	existingRunningIDs := make(map[string]struct{}, len(state.Tools))
	var keptTools []hud.ToolChip
	for _, t := range state.Tools {
		t.ID = layout.EnsureInternalToolCallIDSanitized(t.ID)
		if t.Running && t.ID != "" && tombstones != nil && tombstones[t.ID] > 0 {
			continue
		}
		keptTools = append(keptTools, t)
		if t.ID != "" {
			if t.Running {
				existingRunningIDs[t.ID] = struct{}{}
			} else {
				existingCompletedIDs[t.ID] = struct{}{}
			}
		}
	}

	var activeFromHook []hud.ToolChip
	for _, t := range hs.ActiveTools {
		t.ID = layout.EnsureInternalToolCallIDSanitized(t.ID)
		if t.ID != "" {
			if _, seen := seenSet[t.ID]; seen {
				continue
			}
			if _, already := existingCompletedIDs[t.ID]; already {
				continue
			}
			if _, already := existingRunningIDs[t.ID]; already {
				continue
			}
		}
		t.Name = layout.RedactSensitive(t.Name)
		t.Target = layout.RedactSensitive(t.Target)
		t.Running = true
		activeFromHook = append(activeFromHook, t)
	}

	var completedFromHook []hud.ToolChip
	for _, ev := range hs.CompletedEvents {
		evID := layout.EnsureInternalToolCallIDSanitized(ev.ID)
		if evID != "" {
			if _, already := existingCompletedIDs[evID]; already {
				continue
			}
		}
		if watermarkMs > 0 && ev.CompletedAtMs <= watermarkMs {
			continue
		}
		completedFromHook = append(completedFromHook, hookCompletedToChip(ev))
	}

	if len(activeFromHook) > 0 || len(completedFromHook) > 0 {
		merged := make([]hud.ToolChip, 0, len(activeFromHook)+len(keptTools)+len(completedFromHook))
		merged = append(merged, activeFromHook...)
		merged = append(merged, keptTools...)
		merged = append(merged, completedFromHook...)
		state.Tools = merged
	} else {
		state.Tools = keptTools
	}

	hookUsedMCP := collectHookMCPUsedServers(hs)
	if (state.Activity != nil && state.Activity.MCPErrors > 0) || len(hookUsedMCP) > 0 {
		if state.MCP == nil {
			state.MCP = &hud.MCPInfo{}
		}
		if state.Activity != nil && state.Activity.MCPErrors > state.MCP.ErrorCount {
			state.MCP.ErrorCount = state.Activity.MCPErrors
		}
		if len(hookUsedMCP) > 0 {
			state.MCP.UsedServers = mergeMCPServerListBounded(hookUsedMCP, state.MCP.UsedServers, maxMergedMCPServers)
		}
	}

	mergeHookActiveAgents(state, hs, seenSet)
}

func mergeHookActiveAgents(state *hud.CanonicalState, hs *port.HookSessionState, seenSet map[string]struct{}) {
	if len(hs.ActiveAgents) == 0 {
		return
	}
	var add []port.HookActiveAgent
	for _, ag := range hs.ActiveAgents {
		agID := layout.EnsureInternalToolCallIDSanitized(ag.ID)
		if agID != "" && seenSet != nil {
			if _, seen := seenSet[agID]; seen {
				continue
			}
		}
		ag.ID = agID
		add = append(add, ag)
	}
	if len(add) == 0 {
		return
	}
	if state.Agents == nil {
		state.Agents = &hud.AgentCounts{}
	}
	existingRoles := make(map[string]struct{}, len(state.Agents.Roles))
	for _, r := range state.Agents.Roles {
		existingRoles[r] = struct{}{}
	}
	for _, ag := range add {
		role := layout.RedactSensitive(ag.Role)
		if role == "" {
			role = "agent"
		}
		state.Agents.Running++
		state.Agents.Total++
		if _, ok := existingRoles[role]; !ok && len(state.Agents.Roles) < 3 {
			state.Agents.Roles = append(state.Agents.Roles, role)
			existingRoles[role] = struct{}{}
		}
		state.Agents.Items = append(state.Agents.Items, hud.AgentItem{
			Role:    role,
			Running: true,
		})
	}
}

func hookCompletedToChip(ev port.HookCompletedRecord) hud.ToolChip {
	cat := normalizeActivityCategory(ev.Category, ev.IsMCP)
	var durMs int64
	if ev.StartedAtUnixMs > 0 && ev.CompletedAtMs >= ev.StartedAtUnixMs {
		durMs = ev.CompletedAtMs - ev.StartedAtUnixMs
	}
	return hud.ToolChip{
		ID:                layout.EnsureInternalToolCallIDSanitized(ev.ID),
		Name:              layout.RedactSensitive(ev.Name),
		Target:            layout.RedactSensitive(ev.Target),
		Running:           false,
		DurationMs:        durMs,
		StartedAtUnixMs:   ev.StartedAtUnixMs,
		CompletedAtUnixMs: ev.CompletedAtMs,
		HasError:          ev.HasError,
		IsMCP:             ev.IsMCP || cat == "mcp",
		Category:          cat,
	}
}

func normalizeActivityCategory(cat string, isMCP bool) string {
	switch strings.ToLower(strings.TrimSpace(cat)) {
	case "mcp":
		return "mcp"
	case "agent":
		return "agent"
	case "tool":
		return "tool"
	default:
		if isMCP {
			return "mcp"
		}
		return "tool"
	}
}

// computeNextActivityExpiry returns the earliest future expiry timestamp (Unix ms) among
// currently visible completed transient chips and active in-flight speed projections,
// or 0 if no transient items are awaiting expiry.
func computeNextActivityExpiry(state *hud.CanonicalState, activeSet map[string]struct{}, nowMs int64, retentionSec int) int64 {
	if state == nil || nowMs <= 0 {
		return 0
	}
	var earliest int64

	// 1. Transient completed tool/MCP/agent chips (retentionSec > 0).
	checkTools := activeSet == nil
	if activeSet != nil {
		_, showTools := activeSet["tools"]
		_, showMCP := activeSet["mcp"]
		checkTools = showTools || showMCP
	}
	if checkTools && retentionSec > 0 {
		retentionMs := int64(retentionSec) * 1000
		for _, t := range state.Tools {
			if t.Running || t.CompletedAtUnixMs <= 0 {
				continue
			}
			exp := t.CompletedAtUnixMs + retentionMs
			if exp > nowMs {
				if earliest == 0 || exp < earliest {
					earliest = exp
				}
			}
		}
	}

	// 2. Active non-streaming in-flight speed projection (InFlightStartMs + 300_000ms).
	checkSpeed := activeSet == nil
	if activeSet != nil {
		_, checkSpeed = activeSet["speed"]
	}
	if checkSpeed && state.Speed != nil && state.Speed.InFlight && state.Speed.InFlightStartMs > 0 {
		exp := state.Speed.InFlightStartMs + hud.SpeedInFlightProjectionMaxMs
		if exp > nowMs {
			if earliest == 0 || exp < earliest {
				earliest = exp
			}
		}
	}

	return earliest
}

// maskScopedQuotaSnapshots replaces raw internal account-scoped keys ("agy-<emailHash12>")
// with human-safe display labels ("agy (account)") so internal hashes are never exposed.
func maskScopedQuotaSnapshots(in []port.ScopedQuotaSnapshot) []port.ScopedQuotaSnapshot {
	if len(in) == 0 {
		return in
	}
	agyAcctCount := 0
	for _, qs := range in {
		if strings.HasPrefix(strings.ToLower(strings.TrimSpace(qs.ScopeKey)), "agy-") {
			agyAcctCount++
		}
	}
	out := make([]port.ScopedQuotaSnapshot, len(in))
	idx := 0
	for i, qs := range in {
		cp := qs
		if strings.HasPrefix(strings.ToLower(strings.TrimSpace(cp.ScopeKey)), "agy-") {
			idx++
			if agyAcctCount > 1 {
				cp.ScopeKey = fmt.Sprintf("agy (account %d)", idx)
			} else {
				cp.ScopeKey = "agy (account)"
			}
		}
		out[i] = cp
	}
	return out
}
