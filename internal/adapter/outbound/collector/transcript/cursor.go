package transcript

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"io"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/FlameMida/agent-hud/internal/domain/hud"
	"github.com/FlameMida/agent-hud/internal/domain/layout"
)

const (
	cursorSchemaVersion = 2
	prefixHashSize      = 4096
	maxInspectDetail    = 32
	maxRecentCompleted  = 32
	maxSeenCompletedIDs = 256
)

// CursorState stores SchemaVersion=2 incremental scan state for a single transcript/rollout file.
type CursorState struct {
	SchemaVersion     int                     `json:"schemaVersion"`
	Inode             uint64                  `json:"inode"`
	Offset            int64                   `json:"offset"`
	PrefixSHA256      string                  `json:"prefixSha256"`
	InputTokens       int64                   `json:"inputTokens"`
	OutputTokens      int64                   `json:"outputTokens"`
	CacheReadTokens   int64                   `json:"cacheReadTokens"`
	CacheWriteTokens  int64                   `json:"cacheWriteTokens"`
	TurnDelta         int64                   `json:"turnDelta"`
	LastSpeedTokSec   float64                 `json:"lastSpeedTokSec"`
	FirstTimestamp    int64                   `json:"firstTimestamp"`
	LastTimestamp     int64                   `json:"lastTimestamp"`
	LastTimestampMs   int64                   `json:"lastTimestampMs"`
	Compactions       int                     `json:"compactions"`
	ToolsCompleted    int                     `json:"toolsCompleted,omitempty"`
	MCPCompleted      int                     `json:"mcpCompleted,omitempty"`
	MCPErrors         int                     `json:"mcpErrors,omitempty"`
	AgentsCompleted   int                     `json:"agentsCompleted,omitempty"`
	ActiveTools       map[string]hud.ToolChip `json:"activeTools,omitempty"`
	RecentCompleted   []hud.ToolChip          `json:"recentCompleted,omitempty"`
	SeenCompletedIDs  []string                `json:"seenCompletedIds,omitempty"`
	AgentRunning      int                     `json:"agentRunning"`
	AgentTotal        int                     `json:"agentTotal"`
	AgentRoles        []string                `json:"agentRoles,omitempty"`
	AgentItems        []hud.AgentItem         `json:"agentItems,omitempty"`
	AgentIDIndex      map[string]int          `json:"agentIdIndex,omitempty"`
	TodosDone         int                     `json:"todosDone"`
	TodosTotal        int                     `json:"todosTotal"`
	TodoItems         []hud.TaskItem          `json:"todoItems,omitempty"`
	LatestModel       string                  `json:"latestModel,omitempty"`
	LatestEffortModel string                  `json:"latestEffortModel,omitempty"`
	LatestEffort      string                  `json:"latestEffort,omitempty"`
	LatestContextUsed int64                   `json:"latestContextUsed,omitempty"`
	SawBYOM           bool                    `json:"sawByom,omitempty"`
}

func newEmptyCursor(inode uint64, prefixSHA string) CursorState {
	return CursorState{
		SchemaVersion: cursorSchemaVersion,
		Inode:         inode,
		PrefixSHA256:  prefixSHA,
		ActiveTools:   make(map[string]hud.ToolChip),
		AgentIDIndex:  make(map[string]int),
	}
}

func computePrefixSHA256(f *os.File, fileSize int64) (string, error) {
	n := int64(prefixHashSize)
	if fileSize < n {
		n = fileSize
	}
	if n <= 0 {
		sum := sha256.Sum256(nil)
		return hex.EncodeToString(sum[:]), nil
	}
	buf := make([]byte, n)
	readN, err := f.ReadAt(buf, 0)
	if err != nil && err != io.EOF {
		return "", err
	}
	sum := sha256.Sum256(buf[:readN])
	return hex.EncodeToString(sum[:]), nil
}

func canResumeCursor(cur CursorState, f *os.File, fileSize int64, inode uint64, prefixSHA string) bool {
	// Legacy v1 cursors (SchemaVersion != 2) always trigger a clean v2 full rescan.
	if cur.SchemaVersion != cursorSchemaVersion {
		return false
	}
	if cur.Offset <= 0 || cur.Offset > fileSize {
		return false
	}
	if inode != 0 && cur.Inode != 0 && cur.Inode != inode {
		return false
	}
	if cur.PrefixSHA256 == "" || cur.PrefixSHA256 != prefixSHA {
		return false
	}
	var prev [1]byte
	if _, err := f.ReadAt(prev[:], cur.Offset-1); err != nil || prev[0] != '\n' {
		return false
	}
	return true
}

type rawTranscriptLine struct {
	Type            string          `json:"type"`
	Subtype         string          `json:"subtype"`
	Timestamp       jsontext.Value  `json:"timestamp"`
	CreatedAt       jsontext.Value  `json:"created_at"`
	Model           string          `json:"model"`
	Effort          string          `json:"effort"`
	PerTurnEffort   string          `json:"perTurnEffort"`
	PerTurnEffortSn string          `json:"per_turn_effort"`
	DurationMs      float64         `json:"duration_ms"`
	ElapsedMs       float64         `json:"elapsed_ms"`
	InputTokens     int64           `json:"input_tokens"`
	OutputTokens    int64           `json:"output_tokens"`
	CacheReadToks   int64           `json:"cache_read_tokens"`
	CacheWriteToks  int64           `json:"cache_write_tokens"`
	ToolCalls       []agyToolCall   `json:"tool_calls"`
	Usage           *usageBlock     `json:"usage"`
	Payload         *codexPayload   `json:"payload"`
	Message         *transcriptMsg  `json:"message"`
}

type agyToolCall struct {
	Name string         `json:"name"`
	Args jsontext.Value `json:"args"`
}

type codexPayload struct {
	Type      string         `json:"type"`
	Name      string         `json:"name"`
	CallID    string         `json:"call_id"`
	Arguments jsontext.Value `json:"arguments"`
	Input     jsontext.Value `json:"input"`
	Output    jsontext.Value `json:"output"`
	IsError   bool           `json:"is_error"`
}

type transcriptMsg struct {
	Role            string         `json:"role"`
	Model           string         `json:"model"`
	Effort          string         `json:"effort"`
	PerTurnEffort   string         `json:"perTurnEffort"`
	PerTurnEffortSn string         `json:"per_turn_effort"`
	Usage           *usageBlock    `json:"usage"`
	Content         jsontext.Value `json:"content"`
}

type usageBlock struct {
	InputTokens              int64 `json:"input_tokens"`
	OutputTokens             int64 `json:"output_tokens"`
	CacheReadInputTokens     int64 `json:"cache_read_input_tokens"`
	CacheCreationInputTokens int64 `json:"cache_creation_input_tokens"`
}

type contentBlock struct {
	Type      string         `json:"type"`
	ID        string         `json:"id"`
	Name      string         `json:"name"`
	ToolUseID string         `json:"tool_use_id"`
	IsError   bool           `json:"is_error"`
	Input     jsontext.Value `json:"input"`
}

func (cs *CursorState) applyLine(line []byte) {
	trimmed := bytes.TrimSpace(line)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return
	}
	if cs.ActiveTools == nil {
		cs.ActiveTools = make(map[string]hud.ToolChip)
	}
	if cs.AgentIDIndex == nil {
		cs.AgentIDIndex = make(map[string]int)
	}

	var rec rawTranscriptLine
	if err := json.Unmarshal(trimmed, &rec); err != nil {
		return
	}

	// Track millisecond and second timestamps.
	tsMs := parseTimestampMs(rec.Timestamp)
	if tsMs == 0 {
		tsMs = parseTimestampMs(rec.CreatedAt)
	}
	if tsMs > 0 {
		tsSec := tsMs / 1000
		if cs.FirstTimestamp == 0 || tsSec < cs.FirstTimestamp {
			cs.FirstTimestamp = tsSec
		}
		if tsSec > cs.LastTimestamp {
			cs.LastTimestamp = tsSec
		}
		if tsMs > cs.LastTimestampMs {
			cs.LastTimestampMs = tsMs
		}
	}

	// Compactions.
	if strings.EqualFold(rec.Type, "compact") || strings.EqualFold(rec.Subtype, "compact_boundary") {
		cs.Compactions++
	}

	// Agy top-level PLANNER_RESPONSE line.
	if strings.EqualFold(rec.Type, "PLANNER_RESPONSE") {
		cs.applyAgyPlannerResponse(&rec, tsMs)
		return
	}

	// Codex persisted rollout lines (response_item / event_msg).
	if (rec.Type == "response_item" || rec.Type == "event_msg") && rec.Payload != nil {
		cs.applyCodexRolloutEvent(rec.Type, rec.Payload, tsMs)
		return
	}

	// Model tracking & Claude Tier 2 per-model effort tracking.
	turnModel := strings.TrimSpace(rec.Model)
	if rec.Message != nil && strings.TrimSpace(rec.Message.Model) != "" {
		turnModel = strings.TrimSpace(rec.Message.Model)
	}
	if turnModel != "" {
		cs.LatestModel = turnModel
	}
	isAssistant := strings.EqualFold(rec.Type, "assistant") || (rec.Message != nil && strings.EqualFold(rec.Message.Role, "assistant"))
	if isAssistant {
		if turnModel != "" && !strings.EqualFold(turnModel, cs.LatestEffortModel) {
			// Model switched -> clear stale effort from previous model!
			cs.LatestEffortModel = turnModel
			cs.LatestEffort = ""
		}
		rawEffort := firstNonEmpty(rec.PerTurnEffort, rec.PerTurnEffortSn, rec.Effort)
		if rawEffort == "" && rec.Message != nil {
			rawEffort = firstNonEmpty(rec.Message.PerTurnEffort, rec.Message.PerTurnEffortSn, rec.Message.Effort)
		}
		if rawEffort != "" {
			st, tok := hud.ResolveEffortToken(rawEffort)
			if turnModel != "" {
				cs.LatestEffortModel = turnModel
			}
			switch st {
			case hud.EffortSet:
				cs.LatestEffort = tok
			case hud.EffortDisabled:
				cs.LatestEffort = "off"
			case hud.EffortUnset:
				// Explicit reset (e.g. "auto"/"default") clears stale effort from an earlier turn of the same model.
				cs.LatestEffort = ""
			}
		}
	}

	// Token usage.
	u := rec.Usage
	if u == nil && rec.Message != nil {
		u = rec.Message.Usage
	}
	if u != nil {
		cs.InputTokens += u.InputTokens
		cs.OutputTokens += u.OutputTokens
		cs.CacheReadTokens += u.CacheReadInputTokens
		cs.CacheWriteTokens += u.CacheCreationInputTokens
		ctxUsed := u.InputTokens + u.CacheReadInputTokens + u.CacheCreationInputTokens
		if ctxUsed > 0 {
			cs.LatestContextUsed = ctxUsed
		}
		turnTot := u.InputTokens + u.OutputTokens
		if turnTot > 0 {
			cs.TurnDelta = turnTot
		}
		durMs := rec.DurationMs
		if durMs <= 0 {
			durMs = rec.ElapsedMs
		}
		if u.OutputTokens > 0 && durMs > 0 {
			cs.LastSpeedTokSec = float64(u.OutputTokens) / (durMs / 1000.0)
		}
	}

	// Tool uses, tool results, subagents, todos, and MCP errors inside message.content[].
	if rec.Message != nil && len(rec.Message.Content) > 0 && rec.Message.Content[0] == '[' {
		var blocks []contentBlock
		if err := json.Unmarshal(rec.Message.Content, &blocks); err == nil {
			for _, blk := range blocks {
				switch blk.Type {
				case "tool_use":
					id := strings.TrimSpace(blk.ID)
					if id == "" {
						id = blk.Name
					}
					dispName, isMCP, cat := classifyTranscriptTool(blk.Name, blk.Input)
					target := extractToolTarget(blk.Name, blk.Input)
					cs.ActiveTools[id] = hud.ToolChip{
						ID:              id,
						Name:            dispName,
						Target:          target,
						Running:         true,
						StartedAtUnixMs: tsMs,
						IsMCP:           isMCP,
						Category:        cat,
					}
					if cat == "agent" {
						cs.AgentTotal++
						cs.AgentRunning++
						role := layout.RedactSensitive(extractField(blk.Input, "role", "subagent_type", "description"))
						if role != "" {
							cs.AgentRoles = appendUniqueLimited(cs.AgentRoles, role, 3)
						}
						if len(cs.AgentItems) < maxInspectDetail {
							itemRole := role
							if itemRole == "" {
								itemRole = dispName
							}
							cs.AgentIDIndex[id] = len(cs.AgentItems)
							cs.AgentItems = append(cs.AgentItems, hud.AgentItem{
								Role:    itemRole,
								Running: true,
							})
						}
					}
					if strings.EqualFold(blk.Name, "TodoWrite") {
						done, total, items := extractTodoDetails(blk.Input)
						if total > 0 {
							cs.TodosDone = done
							cs.TodosTotal = total
							cs.TodoItems = items
						}
					}

				case "tool_result":
					if active, ok := cs.ActiveTools[blk.ToolUseID]; ok {
						delete(cs.ActiveTools, blk.ToolUseID)
						durMs := int64(0)
						if tsMs > 0 && active.StartedAtUnixMs > 0 && tsMs >= active.StartedAtUnixMs {
							durMs = tsMs - active.StartedAtUnixMs
						}
						doneChip := hud.ToolChip{
							ID:                blk.ToolUseID,
							Name:              active.Name,
							Target:            active.Target,
							Running:           false,
							DurationMs:        durMs,
							StartedAtUnixMs:   active.StartedAtUnixMs,
							CompletedAtUnixMs: tsMs,
							HasError:          blk.IsError,
							IsMCP:             active.IsMCP,
							Category:          active.Category,
						}
						cs.recordCompletedChip(doneChip)
						if active.Category == "agent" {
							if cs.AgentRunning > 0 {
								cs.AgentRunning--
							}
							if idx, ok := cs.AgentIDIndex[blk.ToolUseID]; ok {
								if idx >= 0 && idx < len(cs.AgentItems) {
									cs.AgentItems[idx].Running = false
								}
								delete(cs.AgentIDIndex, blk.ToolUseID)
							}
						}
					} else if blk.IsError && strings.HasPrefix(strings.ToLower(blk.Name), "mcp__") {
						cs.MCPErrors++
					}
				}
			}
		}
	}
}

func (cs *CursorState) applyAgyPlannerResponse(rec *rawTranscriptLine, tsMs int64) {
	if model := strings.TrimSpace(rec.Model); model != "" {
		cs.LatestModel = model
		if strings.Contains(strings.ToLower(model), "byom") {
			cs.SawBYOM = true
		}
	}
	cs.InputTokens += rec.InputTokens
	cs.OutputTokens += rec.OutputTokens
	cs.CacheReadTokens += rec.CacheReadToks
	cs.CacheWriteTokens += rec.CacheWriteToks
	ctxUsed := rec.InputTokens + rec.CacheReadToks + rec.CacheWriteToks
	if ctxUsed > 0 {
		cs.LatestContextUsed = ctxUsed
	}
	if turnTot := rec.InputTokens + rec.OutputTokens; turnTot > 0 {
		cs.TurnDelta = turnTot
	}

	// Non-hook fallback activity counts from PLANNER_RESPONSE.tool_calls[].
	for _, tc := range rec.ToolCalls {
		if strings.TrimSpace(tc.Name) == "" {
			continue
		}
		dispName, isMCP, cat := classifyTranscriptTool(tc.Name, tc.Args)
		target := extractToolTarget(tc.Name, tc.Args)
		chip := hud.ToolChip{
			Name:              dispName,
			Target:            target,
			Running:           false,
			CompletedAtUnixMs: tsMs,
			IsMCP:             isMCP,
			Category:          cat,
		}
		cs.recordCompletedChip(chip)
	}
}

func (cs *CursorState) applyCodexRolloutEvent(lineType string, p *codexPayload, tsMs int64) {
	if lineType == "event_msg" {
		if strings.EqualFold(p.Type, "task_complete") {
			// Sweep any orphaned running tool calls on task completion.
			clear(cs.ActiveTools)
		}
		return
	}
	// response_item
	switch p.Type {
	case "function_call", "custom_tool_call":
		callID := strings.TrimSpace(p.CallID)
		if callID == "" {
			callID = p.Name
		}
		rawArgs := p.Arguments
		if len(rawArgs) == 0 {
			rawArgs = p.Input
		}
		dispName, isMCP, cat := classifyTranscriptTool(p.Name, rawArgs)
		target := extractToolTarget(p.Name, rawArgs)
		cs.ActiveTools[callID] = hud.ToolChip{
			ID:              callID,
			Name:            dispName,
			Target:          target,
			Running:         true,
			StartedAtUnixMs: tsMs,
			IsMCP:           isMCP,
			Category:        cat,
		}

	case "function_call_output", "custom_tool_call_output":
		callID := strings.TrimSpace(p.CallID)
		if active, ok := cs.ActiveTools[callID]; ok {
			delete(cs.ActiveTools, callID)
			durMs := int64(0)
			if tsMs > 0 && active.StartedAtUnixMs > 0 && tsMs >= active.StartedAtUnixMs {
				durMs = tsMs - active.StartedAtUnixMs
			}
			hasErr := p.IsError || outputIndicatesError(p.Output)
			doneChip := hud.ToolChip{
				ID:                callID,
				Name:              active.Name,
				Target:            active.Target,
				Running:           false,
				DurationMs:        durMs,
				StartedAtUnixMs:   active.StartedAtUnixMs,
				CompletedAtUnixMs: tsMs,
				HasError:          hasErr,
				IsMCP:             active.IsMCP,
				Category:          active.Category,
			}
			cs.recordCompletedChip(doneChip)
		}
	}
}

func (cs *CursorState) recordCompletedChip(chip hud.ToolChip) {
	switch chip.Category {
	case "mcp":
		cs.MCPCompleted++
		if chip.HasError {
			cs.MCPErrors++
		}
	case "agent":
		cs.AgentsCompleted++
	default:
		cs.ToolsCompleted++
	}
	if chip.ID != "" {
		cs.SeenCompletedIDs = appendBoundedString(cs.SeenCompletedIDs, chip.ID, maxSeenCompletedIDs)
	}
	cs.RecentCompleted = append(cs.RecentCompleted, chip)
	if len(cs.RecentCompleted) > maxRecentCompleted {
		cs.RecentCompleted = cs.RecentCompleted[len(cs.RecentCompleted)-maxRecentCompleted:]
	}
}

func appendBoundedString(list []string, val string, max int) []string {
	for _, existing := range list {
		if existing == val {
			return list
		}
	}
	list = append(list, val)
	if len(list) > max {
		list = list[len(list)-max:]
	}
	return list
}

func (cs *CursorState) applyToState(state *hud.CanonicalState, sub agySubagentSummary, now time.Time) {
	totalIn := cs.InputTokens + sub.inTokens
	totalOut := cs.OutputTokens + sub.outTokens
	totalAll := totalIn + totalOut

	if totalAll > 0 || cs.CacheReadTokens > 0 || cs.LastSpeedTokSec > 0 {
		if state.Tokens == nil {
			state.Tokens = &hud.TokenStats{}
		}
		if totalAll >= state.Tokens.Total {
			state.Tokens.Input = totalIn
			state.Tokens.Output = totalOut
			state.Tokens.Total = totalAll
		}
		if cs.TurnDelta > 0 {
			state.Tokens.TurnDelta = cs.TurnDelta
		}
		if cs.LastSpeedTokSec > 0 {
			state.Tokens.SpeedTokSec = cs.LastSpeedTokSec
		}
		if cs.CacheReadTokens > 0 {
			state.Tokens.CacheRead = cs.CacheReadTokens
			state.Tokens.CacheWrite = cs.CacheWriteTokens
			denom := totalIn + cs.CacheReadTokens + cs.CacheWriteTokens
			if denom > 0 {
				pct := float64(cs.CacheReadTokens) * 100.0 / float64(denom)
				state.Tokens.CacheHot = true
				state.Tokens.CacheRatio = &hud.MetricRatio{
					Used:    cs.CacheReadTokens,
					Limit:   denom,
					UsedPct: pct,
					HasPct:  true,
				}
			}
		}
	}

	// Agy BYOM detection from transcript PLANNER_RESPONSE.
	if cs.SawBYOM && strings.EqualFold(state.HostID, "agy") {
		state.BillingMode = "api"
		state.Quotas = nil
	}

	// Context window backfill when Used or Limit is missing.
	if state.Context.Used == 0 && cs.LatestContextUsed > 0 {
		state.Context.Used = cs.LatestContextUsed
	}
	if state.Context.Limit == 0 && state.Context.Used > 0 {
		modelForLimit := strings.TrimSpace(state.Model.ID)
		if modelForLimit == "" {
			modelForLimit = cs.LatestModel
		}
		if lim := hud.DefaultContextWindow(modelForLimit); lim > 0 {
			state.Context.Limit = lim
			state.Context.HasLimit = true
		}
	}
	if state.Context.Limit > 0 && state.Context.Used > 0 && !state.Context.HasPct {
		pct := float64(state.Context.Used) * 100.0 / float64(state.Context.Limit)
		if pct > 100 {
			pct = 100
		}
		state.Context.UsedPct = math.Round(pct*10) / 10
		state.Context.HasPct = true
	}

	// Claude Tier 2 effort backfill matching current model only (overrides Tier 3/4/5 fallback, never overrides Tier 1 stdin).
	if strings.EqualFold(state.HostID, "claude") && state.Model.EffortSource != "stdin" && cs.LatestEffort != "" {
		curModel := strings.TrimSpace(state.Model.ID)
		if curModel == "" || strings.EqualFold(curModel, cs.LatestEffortModel) {
			state.Model.EffortSource = "transcript"
			if cs.LatestEffort == "off" {
				state.Model.ExplicitEffortDisabled = true
				state.Model.Effort = ""
			} else {
				state.Model.ExplicitEffortDisabled = false
				state.Model.Effort = cs.LatestEffort
			}
		}
	}

	if state.DurationSec == 0 && cs.FirstTimestamp > 0 {
		endTS := cs.LastTimestamp
		if endTS <= cs.FirstTimestamp {
			endTS = now.Unix()
		}
		if d := endTS - cs.FirstTimestamp; d > 0 {
			state.DurationSec = d
		}
	}

	// Build deterministic ToolChip list: active tools first, then recent completed tools (+ Agy subagent completed chips).
	var tools []hud.ToolChip
	if len(cs.ActiveTools) > 0 {
		ids := make([]string, 0, len(cs.ActiveTools))
		for id := range cs.ActiveTools {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		for _, id := range ids {
			tools = append(tools, cs.ActiveTools[id])
		}
	}
	if len(cs.RecentCompleted) > 0 {
		tools = append(tools, cs.RecentCompleted...)
	}
	if len(sub.chips) > 0 {
		tools = append(tools, sub.chips...)
	}
	if len(tools) > 0 {
		state.Tools = tools
	}

	agentsCompleted := cs.AgentsCompleted + sub.completed
	if cs.ToolsCompleted > 0 || cs.MCPCompleted > 0 || cs.MCPErrors > 0 || agentsCompleted > 0 || cs.LastTimestampMs > 0 {
		state.Activity = &hud.ActivitySummary{
			ToolsCompleted:     cs.ToolsCompleted,
			MCPCompleted:       cs.MCPCompleted,
			MCPErrors:          cs.MCPErrors,
			AgentsCompleted:    agentsCompleted,
			TranscriptLastTsMs: cs.LastTimestampMs,
			TranscriptSeenIDs:  append([]string(nil), cs.SeenCompletedIDs...),
		}
	}

	subTotal := sub.running + sub.completed
	if state.Agents == nil && (cs.AgentTotal > 0 || subTotal > 0) {
		running := cs.AgentRunning + sub.running
		tot := cs.AgentTotal + subTotal
		roles := append([]string(nil), cs.AgentRoles...)
		for _, r := range sub.roles {
			roles = appendUniqueLimited(roles, r, 3)
		}
		items := append([]hud.AgentItem(nil), cs.AgentItems...)
		items = append(items, sub.items...)
		state.Agents = &hud.AgentCounts{
			Running: running,
			Total:   tot,
			Roles:   roles,
			Items:   items,
		}
	}

	if state.Tasks == nil && cs.TodosTotal > 0 {
		state.Tasks = &hud.TaskCounts{
			Done:  cs.TodosDone,
			Total: cs.TodosTotal,
			Items: append([]hud.TaskItem(nil), cs.TodoItems...),
		}
	}

	if cs.MCPErrors > 0 {
		if state.MCP == nil {
			state.MCP = &hud.MCPInfo{}
		}
		state.MCP.ErrorCount += cs.MCPErrors
	}

	if cs.Compactions > 0 {
		if state.Session == nil {
			state.Session = &hud.SessionMeta{}
		}
		state.Session.Compactions = cs.Compactions
	}
}

func classifyTranscriptTool(rawName string, input jsontext.Value) (displayName string, isMCP bool, category string) {
	name := strings.TrimSpace(rawName)
	low := strings.ToLower(name)
	if low == "agent" || low == "task" || low == "invoke_subagent" {
		role := layout.RedactSensitive(extractField(input, "role", "subagent_type", "description"))
		if role != "" {
			return role, false, "agent"
		}
		return layout.RedactSensitive(name), false, "agent"
	}
	if low == "call_mcp_tool" {
		srv := layout.RedactSensitive(extractField(input, "ServerName", "serverName", "server_name", "server"))
		if srv != "" {
			return "mcp:" + srv, true, "mcp"
		}
		return "mcp", true, "mcp"
	}
	if strings.HasPrefix(low, "mcp__") {
		rest := name[5:]
		srv := rest
		if idx := strings.Index(rest, "__"); idx > 0 {
			srv = rest[:idx]
		}
		srv = layout.RedactSensitive(srv)
		if srv != "" {
			return "mcp:" + srv, true, "mcp"
		}
		return "mcp", true, "mcp"
	}
	if strings.HasPrefix(low, "mcp_") && len(name) > 4 {
		rest := name[4:]
		srv := rest
		if idx := strings.IndexByte(rest, '_'); idx > 0 {
			srv = rest[:idx]
		}
		srv = layout.RedactSensitive(srv)
		if srv != "" {
			return "mcp:" + srv, true, "mcp"
		}
		return "mcp", true, "mcp"
	}
	return layout.RedactSensitive(name), false, "tool"
}

func parseTimestampMs(raw jsontext.Value) int64 {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 {
		return 0
	}
	switch raw[0] {
	case '"':
		var s string
		if json.Unmarshal(raw, &s) == nil && s != "" {
			if ts, err := time.Parse(time.RFC3339Nano, s); err == nil {
				return ts.UnixMilli()
			}
			if ts, err := time.Parse(time.RFC3339, s); err == nil {
				return ts.UnixMilli()
			}
		}
	case '0', '1', '2', '3', '4', '5', '6', '7', '8', '9':
		var num int64
		if json.Unmarshal(raw, &num) == nil && num > 0 {
			if num > 1_000_000_000_000 {
				return num
			}
			return num * 1000
		}
	}
	return 0
}

func outputIndicatesError(raw jsontext.Value) bool {
	if len(raw) == 0 {
		return false
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		low := strings.ToLower(strings.TrimSpace(s))
		return strings.HasPrefix(low, "error:") || strings.Contains(low, `"is_error":true`)
	}
	return false
}

func extractToolTarget(name string, input jsontext.Value) string {
	var raw string
	switch strings.ToLower(name) {
	case "bash", "run_command", "shell_command":
		raw = extractField(input, "command", "CommandLine", "cmd")
	case "read", "edit", "write", "read_file", "edit_file", "write_file":
		p := extractField(input, "file_path", "path", "Path", "TargetFile")
		if p != "" {
			raw = filepath.Base(p)
		}
	default:
		raw = extractField(input, "command", "CommandLine", "path", "Path", "pattern", "query", "Query", "ToolName")
	}
	return layout.RedactSensitive(raw)
}

func extractField(input jsontext.Value, keys ...string) string {
	input = bytes.TrimSpace(input)
	if len(input) == 0 || len(keys) == 0 {
		return ""
	}
	// Handle JSON-encoded string argument payloads (e.g. Codex function_call.arguments).
	if input[0] == '"' {
		var inner string
		if json.Unmarshal(input, &inner) == nil {
			input = bytes.TrimSpace([]byte(inner))
		}
	}
	if len(input) == 0 || input[0] != '{' {
		return ""
	}
	dec := jsontext.NewDecoder(bytes.NewReader(input))
	tok, err := dec.ReadToken()
	if err != nil || tok.Kind() != '{' {
		return ""
	}
	bestRank := len(keys)
	bestVal := ""
	for dec.PeekKind() != '}' {
		kTok, err := dec.ReadToken()
		if err != nil || kTok.Kind() != '"' {
			return ""
		}
		keyName := kTok.String()
		rank := -1
		for i, want := range keys {
			if keyName == want {
				rank = i
				break
			}
		}
		if rank >= 0 && rank < bestRank && dec.PeekKind() == '"' {
			vTok, err := dec.ReadToken()
			if err != nil {
				return ""
			}
			if s := strings.TrimSpace(vTok.String()); s != "" {
				bestRank = rank
				bestVal = s
				if bestRank == 0 {
					return bestVal
				}
			}
			continue
		}
		if err := dec.SkipValue(); err != nil {
			return ""
		}
	}
	return bestVal
}

func extractTodoDetails(input jsontext.Value) (done, total int, items []hud.TaskItem) {
	var body struct {
		Todos []struct {
			Content string `json:"content"`
			Title   string `json:"title"`
			Text    string `json:"text"`
			Status  string `json:"status"`
		} `json:"todos"`
	}
	if err := json.Unmarshal(input, &body); err != nil {
		return 0, 0, nil
	}
	total = len(body.Todos)
	capLen := total
	if capLen > maxInspectDetail {
		capLen = maxInspectDetail
	}
	if capLen > 0 {
		items = make([]hud.TaskItem, 0, capLen)
	}
	for _, td := range body.Todos {
		isDone := strings.EqualFold(td.Status, "completed") || strings.EqualFold(td.Status, "done")
		if isDone {
			done++
		}
		if len(items) < maxInspectDetail {
			txt := firstNonEmpty(td.Content, td.Title, td.Text)
			txt = layout.RedactSensitive(txt)
			if txt != "" {
				items = append(items, hud.TaskItem{
					Text: txt,
					Done: isDone,
				})
			}
		}
	}
	return done, total, items
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}

func appendUniqueLimited(list []string, val string, max int) []string {
	for _, existing := range list {
		if existing == val {
			return list
		}
	}
	if len(list) >= max {
		return list
	}
	return append(list, val)
}
