package transcript

import (
	"bytes"
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"fmt"
	"math"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/FlameMida/agent-hud/internal/domain/hud"
	"github.com/FlameMida/agent-hud/internal/domain/layout"
)

const (
	cursorSchemaVersion          = 3
	cursorCorrelationEncodingVer = 1
	cursorSanitizationVer        = 1
	cursorTelemetryFieldsVersion = 2
	anonToolIDPrefix             = "__hud_anon:"
	prefixHashSize               = 4096
	maxInspectDetail             = 32
	maxRecentCompleted           = 32
	maxSeenCompletedIDs          = 256
	maxAgyStepResponses          = 256
	maxMCPUsedServers            = 16
	maxAnonQueueKeys             = 64
	maxAnonQueueDepth            = 32
)

var (
	reValidCID        = regexp.MustCompile(`^cid-[0-9a-f]{16}$`)
	reValidAnonKey    = regexp.MustCompile(`^k-[0-9a-f]{12}$`)
	reValidAnonToolID = regexp.MustCompile(`^__hud_anon:[0-9]+$`)
)

// AgyStepResponse records a parsed Agy main-agent PLANNER_RESPONSE entry for hook step-range matching.
type AgyStepResponse struct {
	StepIndex    int    `json:"stepIndex"`
	HasStepIndex bool   `json:"hasStepIndex,omitempty"`
	Model        string `json:"model,omitempty"`
	OutputTokens int64  `json:"outputTokens"`
	TimestampMs  int64  `json:"timestampMs,omitempty"`
}

// CursorState stores SchemaVersion=3 incremental scan state for a single transcript/rollout file.
type CursorState struct {
	SchemaVersion              int                            `json:"schemaVersion"`
	CorrelationEncodingVersion int                            `json:"correlationEncodingVersion,omitempty"`
	SanitizationVersion        int                            `json:"sanitizationVersion,omitempty"`
	TelemetryFieldsVersion     int                            `json:"telemetryFieldsVersion,omitempty"`
	SourceGen                  uint64                         `json:"sourceGen"`
	SourceGenUnanchored        bool                           `json:"sourceGenUnanchored,omitempty"`
	UnanchoredSawRebuild       bool                           `json:"unanchoredSawRebuild,omitempty"`
	Inode                      uint64                         `json:"inode"`
	Offset                     int64                          `json:"offset"`
	PrefixSHA256               string                         `json:"prefixSha256,omitempty"`
	FirstLineSHA256            string                         `json:"firstLineSha256"`
	Prefix4KSHA256             string                         `json:"prefix4kSha256"`
	TailWindowSHA256           string                         `json:"tailWindowSha256"`
	AlignedPrefixOffset        int64                          `json:"alignedPrefixOffset,omitempty"`
	AlignedPrefixHashState     []byte                         `json:"alignedPrefixHashState,omitempty"`
	FullPrefixSHA256           string                         `json:"fullPrefixSha256,omitempty"`
	LineOrdinal                int64                          `json:"lineOrdinal,omitempty"`
	InputTokens                int64                          `json:"inputTokens"`
	OutputTokens               int64                          `json:"outputTokens"`
	CacheReadTokens            int64                          `json:"cacheReadTokens"`
	CacheWriteTokens           int64                          `json:"cacheWriteTokens"`
	ReasoningTokens            int64                          `json:"reasoningTokens,omitempty"`
	TurnDelta                  int64                          `json:"turnDelta"`
	LastSpeedTokSec            float64                        `json:"lastSpeedTokSec"`
	FirstTimestamp             int64                          `json:"firstTimestamp"`
	LastTimestamp              int64                          `json:"lastTimestamp"`
	LastTimestampMs            int64                          `json:"lastTimestampMs"`
	Compactions                int                            `json:"compactions"`
	ToolsCompleted             int                            `json:"toolsCompleted,omitempty"`
	MCPCompleted               int                            `json:"mcpCompleted,omitempty"`
	MCPErrors                  int                            `json:"mcpErrors,omitempty"`
	MCPUsedServers             []string                       `json:"mcpUsedServers,omitempty"`
	AnonToolSeq                uint64                         `json:"anonToolSeq,omitempty"`
	AnonQueues                 map[string][]string            `json:"anonQueues,omitempty"`
	AgentsCompleted            int                            `json:"agentsCompleted,omitempty"`
	ActiveTools                map[string]hud.ToolChip        `json:"activeTools,omitempty"`
	RecentCompleted            []hud.ToolChip                 `json:"recentCompleted,omitempty"`
	SeenCompletedIDs           []string                       `json:"seenCompletedIds,omitempty"`
	AgentRunning               int                            `json:"agentRunning"`
	AgentTotal                 int                            `json:"agentTotal"`
	AgentRoles                 []string                       `json:"agentRoles,omitempty"`
	AgentItems                 []hud.AgentItem                `json:"agentItems,omitempty"`
	AgentIDIndex               map[string]int                 `json:"agentIdIndex,omitempty"`
	TodosDone                  int                            `json:"todosDone"`
	TodosTotal                 int                            `json:"todosTotal"`
	TodoItems                  []hud.TaskItem                 `json:"todoItems,omitempty"`
	LatestModel                string                         `json:"latestModel,omitempty"`
	LatestEffortModel          string                         `json:"latestEffortModel,omitempty"`
	LatestEffort               string                         `json:"latestEffort,omitempty"`
	LatestContextUsed          int64                          `json:"latestContextUsed,omitempty"`
	LatestContextLimit         int64                          `json:"latestContextLimit,omitempty"`
	LatestContextEstimated     bool                           `json:"latestContextEstimated,omitempty"`
	LatestContextModel         string                         `json:"latestContextModel,omitempty"`
	SawBYOM                    bool                           `json:"sawByom,omitempty"`
	ModelUsage                 map[string]hud.ModelTokenUsage `json:"modelUsage,omitempty"`
	ClaudeCostState            *ClaudeCostState               `json:"claudeCostState,omitempty"`
	SpeedSamples               []hud.SpeedSample              `json:"speedSamples,omitempty"`
	InFlightStartMs            int64                          `json:"inFlightStartMs,omitempty"`
	AgyStepResponses           []AgyStepResponse              `json:"agyStepResponses,omitempty"`
	ClaudeTrack                *claudeTrackState              `json:"claudeTrack,omitempty"`
	Codex                      *codexRolloutState             `json:"codex,omitempty"`
}

func newEmptyCursor(inode uint64, head HeadAnchor, tailSHA string) CursorState {
	return CursorState{
		SchemaVersion:              cursorSchemaVersion,
		CorrelationEncodingVersion: cursorCorrelationEncodingVer,
		SanitizationVersion:        cursorSanitizationVer,
		TelemetryFieldsVersion:     cursorTelemetryFieldsVersion,
		SourceGen:                  1,
		Inode:                      inode,
		PrefixSHA256:               head.Prefix4KSHA256,
		FirstLineSHA256:            head.FirstLineSHA256,
		Prefix4KSHA256:             head.Prefix4KSHA256,
		TailWindowSHA256:           tailSHA,
		FullPrefixSHA256:           emptySHA256Hex,
		ActiveTools:                make(map[string]hud.ToolChip),
		AnonQueues:                 make(map[string][]string),
		AgentIDIndex:               make(map[string]int),
		ModelUsage:                 make(map[string]hud.ModelTokenUsage),
	}
}

func (cs CursorState) clone() CursorState {
	out := cs
	if cs.AlignedPrefixHashState != nil {
		out.AlignedPrefixHashState = append([]byte(nil), cs.AlignedPrefixHashState...)
	}
	if cs.MCPUsedServers != nil {
		out.MCPUsedServers = append([]string(nil), cs.MCPUsedServers...)
	}
	if cs.AnonQueues != nil {
		out.AnonQueues = make(map[string][]string, len(cs.AnonQueues))
		for k, q := range cs.AnonQueues {
			out.AnonQueues[k] = append([]string(nil), q...)
		}
	}
	if cs.ActiveTools != nil {
		out.ActiveTools = make(map[string]hud.ToolChip, len(cs.ActiveTools))
		for k, v := range cs.ActiveTools {
			out.ActiveTools[k] = v
		}
	}
	if cs.RecentCompleted != nil {
		out.RecentCompleted = append([]hud.ToolChip(nil), cs.RecentCompleted...)
	}
	if cs.SeenCompletedIDs != nil {
		out.SeenCompletedIDs = append([]string(nil), cs.SeenCompletedIDs...)
	}
	if cs.AgentRoles != nil {
		out.AgentRoles = append([]string(nil), cs.AgentRoles...)
	}
	if cs.AgentItems != nil {
		out.AgentItems = append([]hud.AgentItem(nil), cs.AgentItems...)
	}
	if cs.AgentIDIndex != nil {
		out.AgentIDIndex = make(map[string]int, len(cs.AgentIDIndex))
		for k, v := range cs.AgentIDIndex {
			out.AgentIDIndex[k] = v
		}
	}
	if cs.TodoItems != nil {
		out.TodoItems = append([]hud.TaskItem(nil), cs.TodoItems...)
	}
	if cs.ModelUsage != nil {
		out.ModelUsage = make(map[string]hud.ModelTokenUsage, len(cs.ModelUsage))
		for k, v := range cs.ModelUsage {
			out.ModelUsage[k] = v
		}
	}
	if cs.ClaudeCostState != nil {
		cp := *cs.ClaudeCostState
		out.ClaudeCostState = &cp
	}
	if cs.SpeedSamples != nil {
		out.SpeedSamples = append([]hud.SpeedSample(nil), cs.SpeedSamples...)
	}
	if cs.AgyStepResponses != nil {
		out.AgyStepResponses = append([]AgyStepResponse(nil), cs.AgyStepResponses...)
	}
	if cs.ClaudeTrack != nil {
		ct := &claudeTrackState{
			PendingAPIReqMs: cs.ClaudeTrack.PendingAPIReqMs,
		}
		if cs.ClaudeTrack.APIRequests != nil {
			ct.APIRequests = make(map[string]int64, len(cs.ClaudeTrack.APIRequests))
			for k, v := range cs.ClaudeTrack.APIRequests {
				ct.APIRequests[k] = v
			}
		}
		if cs.ClaudeTrack.APIRequestOrder != nil {
			ct.APIRequestOrder = append([]string(nil), cs.ClaudeTrack.APIRequestOrder...)
		}
		if cs.ClaudeTrack.Messages != nil {
			ct.Messages = make(map[string]*claudeTrackedMsg, len(cs.ClaudeTrack.Messages))
			for k, v := range cs.ClaudeTrack.Messages {
				if v != nil {
					cp := *v
					ct.Messages[k] = &cp
				}
			}
		}
		if cs.ClaudeTrack.MessageOrder != nil {
			ct.MessageOrder = append([]string(nil), cs.ClaudeTrack.MessageOrder...)
		}
		if cs.ClaudeTrack.Aliases != nil {
			ct.Aliases = make(map[string]string, len(cs.ClaudeTrack.Aliases))
			for k, v := range cs.ClaudeTrack.Aliases {
				ct.Aliases[k] = v
			}
		}
		out.ClaudeTrack = ct
	}
	if cs.Codex != nil {
		cx := *cs.Codex
		if cs.Codex.SeenResponseIDs != nil {
			cx.SeenResponseIDs = append([]string(nil), cs.Codex.SeenResponseIDs...)
		}
		if cs.Codex.TurnGenIntervals != nil {
			cx.TurnGenIntervals = append([]timeInterval(nil), cs.Codex.TurnGenIntervals...)
		}
		if cs.Codex.TurnToolIntervals != nil {
			cx.TurnToolIntervals = append([]timeInterval(nil), cs.Codex.TurnToolIntervals...)
		}
		if cs.Codex.TurnOpenTools != nil {
			cx.TurnOpenTools = make(map[string]int64, len(cs.Codex.TurnOpenTools))
			for k, v := range cs.Codex.TurnOpenTools {
				cx.TurnOpenTools[k] = v
			}
		}
		out.Codex = &cx
	}
	return out
}

type rawTranscriptLine struct {
	Type                           string         `json:"type"`
	Subtype                        string         `json:"subtype"`
	ID                             string         `json:"id"`
	UUID                           string         `json:"uuid"`
	RequestRef                     string         `json:"requestRef"`
	RequestID                      string         `json:"requestId"`
	APIBlockIndex                  *int           `json:"apiBlockIndex"`
	ThinkingDurationMs             int64          `json:"thinkingDurationMs"`
	IsAPIErrorMessage              bool           `json:"isApiErrorMessage"`
	IsSidechain                    bool           `json:"isSidechain"`
	TotalCostUSD                   float64        `json:"totalCostUSD"`
	TotalAPIDurationWithoutRetries int64          `json:"totalAPIDurationWithoutRetries"`
	HasUnknownModelCost            bool           `json:"hasUnknownModelCost"`
	Ordinal                        *int64         `json:"ordinal"`
	StepIndex                      *int           `json:"step_index"`
	Timestamp                      jsontext.Value `json:"timestamp"`
	CreatedAt                      jsontext.Value `json:"created_at"`
	Model                          string         `json:"model"`
	Effort                         string         `json:"effort"`
	PerTurnEffort                  string         `json:"perTurnEffort"`
	PerTurnEffortSn                string         `json:"per_turn_effort"`
	DurationMs                     float64        `json:"duration_ms"`
	ElapsedMs                      float64        `json:"elapsed_ms"`
	InputTokens                    int64          `json:"input_tokens"`
	OutputTokens                   int64          `json:"output_tokens"`
	CacheReadToks                  int64          `json:"cache_read_tokens"`
	CacheWriteToks                 int64          `json:"cache_write_tokens"`
	ToolCalls                      []agyToolCall  `json:"tool_calls"`
	Usage                          *usageBlock    `json:"usage"`
	Payload                        *codexPayload  `json:"payload"`
	Message                        *transcriptMsg `json:"message"`
}

type agyToolCall struct {
	Name string         `json:"name"`
	Args jsontext.Value `json:"args"`
}

type codexTokenUsage struct {
	InputTokens           int64 `json:"input_tokens"`
	CachedInputTokens     int64 `json:"cached_input_tokens"`
	CacheWriteInputTokens int64 `json:"cache_write_input_tokens"`
	OutputTokens          int64 `json:"output_tokens"`
	ReasoningOutputTokens int64 `json:"reasoning_output_tokens"`
	TotalTokens           int64 `json:"total_tokens"`
}

type codexTokenCountInfo struct {
	TotalTokenUsage    *codexTokenUsage `json:"total_token_usage"`
	LastTokenUsage     *codexTokenUsage `json:"last_token_usage"`
	ModelContextWindow int64            `json:"model_context_window"`
}

type codexCompletedItem struct {
	Type        string         `json:"type"`
	StartedAt   jsontext.Value `json:"started_at"`
	CompletedAt jsontext.Value `json:"completed_at"`
}

type codexPayload struct {
	Type                        string               `json:"type"`
	ID                          string               `json:"id"`
	ModelProvider               string               `json:"model_provider"`
	SubagentHistoryStartOrdinal int64                `json:"subagent_history_start_ordinal"`
	TurnID                      string               `json:"turn_id"`
	Model                       string               `json:"model"`
	ResponseID                  string               `json:"response_id"`
	Usage                       *codexTokenUsage     `json:"usage"`
	TurnTokenUsage              *codexTokenUsage     `json:"turn_token_usage"`
	ThreadTokenUsage            *codexTokenUsage     `json:"thread_token_usage"`
	Info                        *codexTokenCountInfo `json:"info"`
	Item                        *codexCompletedItem  `json:"item"`
	Name                        string               `json:"name"`
	CallID                      string               `json:"call_id"`
	Arguments                   jsontext.Value       `json:"arguments"`
	Input                       jsontext.Value       `json:"input"`
	Output                      jsontext.Value       `json:"output"`
	IsError                     bool                 `json:"is_error"`
}

type transcriptMsg struct {
	ID              string         `json:"id"`
	Role            string         `json:"role"`
	Model           string         `json:"model"`
	StopReason      string         `json:"stop_reason"`
	Effort          string         `json:"effort"`
	PerTurnEffort   string         `json:"perTurnEffort"`
	PerTurnEffortSn string         `json:"per_turn_effort"`
	Usage           *usageBlock    `json:"usage"`
	Content         jsontext.Value `json:"content"`
}

type cacheCreationBreakdown struct {
	Ephemeral5mInputTokens int64 `json:"ephemeral_5m_input_tokens"`
	Ephemeral1hInputTokens int64 `json:"ephemeral_1h_input_tokens"`
}

type usageBlock struct {
	InputTokens              int64                   `json:"input_tokens"`
	OutputTokens             int64                   `json:"output_tokens"`
	CacheReadInputTokens     int64                   `json:"cache_read_input_tokens"`
	CacheCreationInputTokens int64                   `json:"cache_creation_input_tokens"`
	CacheCreation            *cacheCreationBreakdown `json:"cache_creation"`
}

type contentBlock struct {
	Type      string         `json:"type"`
	ID        string         `json:"id"`
	Name      string         `json:"name"`
	ToolUseID string         `json:"tool_use_id"`
	IsError   bool           `json:"is_error"`
	Input     jsontext.Value `json:"input"`
	Text      string         `json:"text"`
	Thinking  string         `json:"thinking"`
	Signature string         `json:"signature"`
}

func (cs *CursorState) applyLineWithContext(line []byte, expectedSessionID string) {
	trimmed := bytes.TrimSpace(line)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return
	}
	cs.LineOrdinal++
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

	lineOrd := cs.LineOrdinal
	if rec.Ordinal != nil {
		lineOrd = *rec.Ordinal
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
		cs.LatestContextUsed = 0
		cs.LatestContextEstimated = false
	}

	// Claude api-request & cost-state lines.
	if strings.EqualFold(rec.Type, "api-request") || strings.EqualFold(rec.Type, "api_request") {
		cs.applyClaudeAPIRequest(&rec, tsMs)
		return
	}
	if strings.EqualFold(rec.Type, "cost-state") || strings.EqualFold(rec.Type, "cost_state") {
		cs.applyClaudeCostState(&rec, tsMs)
		return
	}

	// Agy top-level CHECKPOINT (context compaction) and PLANNER_RESPONSE lines.
	if strings.EqualFold(rec.Type, "CHECKPOINT") {
		cs.Compactions++
		cs.LatestContextUsed = 0
		cs.LatestContextEstimated = false
		cs.LatestContextModel = ""
		return
	}
	if strings.EqualFold(rec.Type, "PLANNER_RESPONSE") {
		cs.applyAgyPlannerResponse(&rec, tsMs)
		return
	}

	// Codex persisted rollout lines (session_meta, turn_context, token_usage_record, response_item, event_msg).
	if cs.applyCodexLine(&rec, tsMs, lineOrd, expectedSessionID) {
		return
	}

	// Model tracking & Claude Tier 2 per-model effort tracking (ignore sidechain/synthetic subagent lines).
	rawTurnModel := strings.TrimSpace(rec.Model)
	if rec.Message != nil && strings.TrimSpace(rec.Message.Model) != "" {
		rawTurnModel = strings.TrimSpace(rec.Message.Model)
	}
	isSyntheticModel := strings.EqualFold(rawTurnModel, "<synthetic>")
	turnModel := ""
	if rawTurnModel != "" && !isSyntheticModel {
		turnModel = layout.SanitizeExternalModelIdentifier(rawTurnModel, "model")
	}
	if turnModel != "" && !rec.IsSidechain && !isSyntheticModel {
		cs.LatestModel = turnModel
	}
	isAssistant := strings.EqualFold(rec.Type, "assistant") || (rec.Message != nil && strings.EqualFold(rec.Message.Role, "assistant"))
	if isAssistant && !rec.IsSidechain && !isSyntheticModel {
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

	var blocks []contentBlock
	if rec.Message != nil {
		blocks = parseContentBlocks(rec.Message.Content)
	}

	// Claude assistant usage, alias bridging, 10-dim dual-bucket ModelUsage, and speed/TTFT.
	if isAssistant {
		cs.applyClaudeAssistantUsageAndSpeed(&rec, blocks, turnModel, tsMs)
	} else {
		// Non-assistant line with top-level/message usage (legacy fallback).
		u := rec.Usage
		if u == nil && rec.Message != nil {
			u = rec.Message.Usage
		}
		if u != nil {
			vec := claudeUsageToVector(u)
			cs.InputTokens += vec.UncachedInput
			cs.OutputTokens += vec.Output
			cs.CacheReadTokens += vec.CacheRead
			cs.CacheWriteTokens += vec.CacheWrite5m + vec.CacheWrite1h
			prompt := vec.UncachedInput + vec.CacheRead + vec.CacheWrite5m + vec.CacheWrite1h
			if prompt > 0 && !rec.IsSidechain && !isSyntheticModel {
				cs.LatestContextUsed = prompt
			}
			if turnTot := vec.UncachedInput + vec.Output; turnTot > 0 {
				cs.TurnDelta = turnTot
			}
			model := turnModel
			if model == "" {
				model = cs.LatestModel
			}
			cs.addModelUsageVector(model, prompt > longContextThresholdTokens, vec)
			durMs := rec.DurationMs
			if durMs <= 0 {
				durMs = rec.ElapsedMs
			}
			if vec.Output > 0 && durMs > 0 {
				cs.LastSpeedTokSec = float64(vec.Output) / (durMs / 1000.0)
			}
		}
	}

	// Tool uses, tool results, subagents, todos, and MCP errors inside message.content[].
	if len(blocks) > 0 {
		for _, blk := range blocks {
			switch blk.Type {
			case "tool_use":
				id := cs.resolveToolStartID(blk.ID, blk.Name)
				dispName, isMCP, cat := classifyTranscriptTool(blk.Name, blk.Input)
				target := extractToolTarget(blk.Name, blk.Input)
				if isMCP {
					cs.recordMCPUsedServer(dispName)
				}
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
				id, matched := cs.resolveToolEndID(blk.ToolUseID, blk.Name)
				if matched {
					active := cs.ActiveTools[id]
					delete(cs.ActiveTools, id)
					durMs := int64(0)
					if tsMs > 0 && active.StartedAtUnixMs > 0 && tsMs >= active.StartedAtUnixMs {
						durMs = tsMs - active.StartedAtUnixMs
					}
					doneChip := hud.ToolChip{
						ID:                id,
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
						if idx, ok := cs.AgentIDIndex[id]; ok {
							if idx >= 0 && idx < len(cs.AgentItems) {
								cs.AgentItems[idx].Running = false
							}
							delete(cs.AgentIDIndex, id)
						}
					}
				} else if blk.IsError && strings.HasPrefix(strings.ToLower(blk.Name), "mcp__") {
					cs.MCPErrors++
					if dispName, isMCP, _ := classifyTranscriptTool(blk.Name, nil); isMCP {
						cs.recordMCPUsedServer(dispName)
					}
				}
			}
		}
	}
}

func (cs *CursorState) applyAgyPlannerResponse(rec *rawTranscriptLine, tsMs int64) {
	rawModel := strings.TrimSpace(rec.Model)
	if rawModel != "" {
		// Detect BYOM on raw model name BEFORE sanitization.
		if strings.Contains(strings.ToLower(rawModel), "byom") {
			cs.SawBYOM = true
		}
	}
	modelFromThisResponse := layout.SanitizeExternalModelIdentifier(rawModel, "model")
	model := modelFromThisResponse
	if model != "" {
		cs.LatestModel = model
	} else {
		model = cs.LatestModel
	}
	inTok := maxInt64(0, rec.InputTokens)
	outTok := maxInt64(0, rec.OutputTokens)
	cacheRead := maxInt64(0, rec.CacheReadToks)
	cacheWrite := maxInt64(0, rec.CacheWriteToks)

	cs.InputTokens += inTok
	cs.OutputTokens += outTok
	cs.CacheReadTokens += cacheRead
	cs.CacheWriteTokens += cacheWrite
	ctxUsed := inTok + cacheRead + cacheWrite
	if ctxUsed > 0 {
		cs.LatestContextUsed = ctxUsed
		// Strictly bind LatestContextModel to THIS response's model (never inherit cs.LatestModel).
		cs.LatestContextModel = modelFromThisResponse
	}
	if turnTot := inTok + outTok; turnTot > 0 {
		cs.TurnDelta = turnTot
	}

	// Accumulate 10-dim dual-bucket ModelUsage (frozen at parse time).
	cs.addModelUsageVector(model, ctxUsed > longContextThresholdTokens, hud.TokenPricingVector{
		UncachedInput: inTok,
		Output:        outTok,
		CacheRead:     cacheRead,
		CacheWrite5m:  cacheWrite,
	})

	// Record PLANNER_RESPONSE step_index metadata for Agy Hook invocation-range matching.
	stepResp := AgyStepResponse{
		Model:        model,
		OutputTokens: outTok,
		TimestampMs:  tsMs,
	}
	if rec.StepIndex != nil {
		stepResp.StepIndex = *rec.StepIndex
		stepResp.HasStepIndex = true
	}
	cs.AgyStepResponses = append(cs.AgyStepResponses, stepResp)
	if len(cs.AgyStepResponses) > maxAgyStepResponses {
		cs.AgyStepResponses = append([]AgyStepResponse(nil), cs.AgyStepResponses[len(cs.AgyStepResponses)-maxAgyStepResponses:]...)
	}

	// Non-hook fallback activity counts from PLANNER_RESPONSE.tool_calls[].
	for _, tc := range rec.ToolCalls {
		if strings.TrimSpace(tc.Name) == "" {
			continue
		}
		dispName, isMCP, cat := classifyTranscriptTool(tc.Name, tc.Args)
		target := extractToolTarget(tc.Name, tc.Args)
		if isMCP {
			cs.recordMCPUsedServer(dispName)
		}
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

func (cs *CursorState) applyCodexRolloutEvent(lineType string, p *codexPayload, tsMs int64) string {
	if lineType == "event_msg" {
		if strings.EqualFold(p.Type, "task_complete") {
			// Sweep any orphaned running tool calls on task completion.
			clear(cs.ActiveTools)
			clear(cs.AnonQueues)
		}
		return ""
	}
	// response_item
	switch p.Type {
	case "function_call", "custom_tool_call":
		callID := cs.resolveToolStartID(p.CallID, p.Name)
		rawArgs := p.Arguments
		if len(rawArgs) == 0 {
			rawArgs = p.Input
		}
		dispName, isMCP, cat := classifyTranscriptTool(p.Name, rawArgs)
		target := extractToolTarget(p.Name, rawArgs)
		if isMCP {
			cs.recordMCPUsedServer(dispName)
		}
		cs.ActiveTools[callID] = hud.ToolChip{
			ID:              callID,
			Name:            dispName,
			Target:          target,
			Running:         true,
			StartedAtUnixMs: tsMs,
			IsMCP:           isMCP,
			Category:        cat,
		}
		return callID

	case "function_call_output", "custom_tool_call_output":
		callID, matched := cs.resolveToolEndID(p.CallID, p.Name)
		if matched {
			active := cs.ActiveTools[callID]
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
			return callID
		}
		return callID
	}
	return ""
}

func (cs *CursorState) recordMCPUsedServer(dispName string) {
	if !strings.HasPrefix(strings.ToLower(dispName), "mcp:") {
		return
	}
	srv := layout.RedactMCPServerName(dispName[4:])
	if srv == "" || strings.EqualFold(srv, "agent-hud") {
		return
	}
	next := make([]string, 0, min(len(cs.MCPUsedServers)+1, maxMCPUsedServers))
	next = append(next, srv)
	for _, existing := range cs.MCPUsedServers {
		if existing == srv {
			continue
		}
		next = append(next, existing)
		if len(next) >= maxMCPUsedServers {
			break
		}
	}
	cs.MCPUsedServers = next
}

func (cs *CursorState) resolveToolStartID(rawID, rawToolName string) string {
	trimmed := strings.TrimSpace(rawID)
	if trimmed != "" {
		return layout.SanitizeExternalToolCallID(trimmed)
	}
	cs.AnonToolSeq++
	id := fmt.Sprintf("%s%d", anonToolIDPrefix, cs.AnonToolSeq)
	if corrKey := layout.AnonToolCorrKey(rawToolName); corrKey != "" {
		if cs.AnonQueues == nil {
			cs.AnonQueues = make(map[string][]string)
		}
		if _, exists := cs.AnonQueues[corrKey]; !exists && len(cs.AnonQueues) >= maxAnonQueueKeys {
			for k, q := range cs.AnonQueues {
				if len(q) == 0 {
					delete(cs.AnonQueues, k)
					break
				}
			}
			if len(cs.AnonQueues) >= maxAnonQueueKeys {
				for k := range cs.AnonQueues {
					delete(cs.AnonQueues, k)
					break
				}
			}
		}
		q := append(cs.AnonQueues[corrKey], id)
		if len(q) > maxAnonQueueDepth {
			q = q[len(q)-maxAnonQueueDepth:]
		}
		cs.AnonQueues[corrKey] = q
	}
	return id
}

func (cs *CursorState) resolveToolEndID(rawID, rawToolName string) (string, bool) {
	trimmed := strings.TrimSpace(rawID)
	if trimmed != "" {
		sid := layout.SanitizeExternalToolCallID(trimmed)
		_, exists := cs.ActiveTools[sid]
		return sid, exists
	}
	rawName := strings.TrimSpace(rawToolName)
	if rawName != "" {
		corrKey := layout.AnonToolCorrKey(rawName)
		if corrKey != "" && len(cs.AnonQueues) > 0 {
			q := cs.AnonQueues[corrKey]
			for len(q) > 0 {
				cand := q[0]
				q = q[1:]
				if _, exists := cs.ActiveTools[cand]; exists {
					if len(q) == 0 {
						delete(cs.AnonQueues, corrKey)
					} else {
						cs.AnonQueues[corrKey] = q
					}
					return cand, true
				}
			}
			delete(cs.AnonQueues, corrKey)
		}
		return "", false
	}
	// Unnamed end: conservatively close ONLY when there is a single running __hud_anon:* tool.
	soleID := ""
	anonCount := 0
	for id := range cs.ActiveTools {
		if strings.HasPrefix(id, anonToolIDPrefix) {
			anonCount++
			soleID = id
		}
	}
	if anonCount != 1 || soleID == "" {
		return "", false
	}
	for k, q := range cs.AnonQueues {
		filtered := q[:0]
		for _, item := range q {
			if item != soleID {
				filtered = append(filtered, item)
			}
		}
		if len(filtered) == 0 {
			delete(cs.AnonQueues, k)
		} else {
			cs.AnonQueues[k] = filtered
		}
	}
	return soleID, true
}

func sanitizeLoadedCursor(cs *CursorState) bool {
	if cs == nil {
		return false
	}
	needCorr := cs.CorrelationEncodingVersion < cursorCorrelationEncodingVer
	needSan := cs.SanitizationVersion < cursorSanitizationVer
	dirty := needCorr || needSan

	sanToolID := func(raw string) string {
		if raw == "" {
			return ""
		}
		if needSan {
			return layout.SanitizeExternalToolCallID(raw)
		}
		return layout.EnsureInternalToolCallIDSanitized(raw)
	}
	sanModel := func(raw, kind string) string {
		if raw == "" {
			return ""
		}
		if needSan {
			return layout.SanitizeExternalModelIdentifier(raw, kind)
		}
		return layout.EnsureInternalModelSanitized(raw, kind)
	}
	sanCID := func(raw string) string {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			return ""
		}
		if needCorr || !reValidCID.MatchString(trimmed) {
			return layout.EncodeCorrelationID(trimmed)
		}
		return trimmed
	}
	sanEffort := func(raw string) string {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			return ""
		}
		if trimmed == "off" {
			return "off"
		}
		if st, tok := hud.ResolveEffortToken(trimmed); st == hud.EffortSet && tok == trimmed && layout.RedactText(trimmed) == trimmed {
			return trimmed
		}
		return layout.RedactSensitive(trimmed)
	}
	sanToolName := func(raw string, isMCP bool, cat string) string {
		if raw == "" {
			return ""
		}
		low := strings.ToLower(strings.TrimSpace(raw))
		if isMCP || strings.EqualFold(cat, "mcp") || strings.HasPrefix(low, "mcp__") || strings.HasPrefix(low, "mcp:") {
			switch {
			case strings.HasPrefix(low, "mcp:"):
				srv := layout.RedactMCPServerName(raw[4:])
				if srv != "" {
					return "mcp:" + srv
				}
				return "mcp"
			case strings.HasPrefix(low, "mcp__"):
				rest := raw[5:]
				if idx := strings.Index(rest, "__"); idx > 0 {
					rest = rest[:idx]
				}
				srv := layout.RedactMCPServerName(rest)
				if srv != "" {
					return "mcp:" + srv
				}
				return "mcp"
			}
		}
		return layout.RedactSensitive(raw)
	}

	if nv := sanModel(cs.LatestModel, "model"); nv != cs.LatestModel {
		cs.LatestModel = nv
		dirty = true
	}
	if nv := sanModel(cs.LatestContextModel, "model"); nv != cs.LatestContextModel {
		cs.LatestContextModel = nv
		dirty = true
	}
	if nv := sanModel(cs.LatestEffortModel, "model"); nv != cs.LatestEffortModel {
		cs.LatestEffortModel = nv
		dirty = true
	}
	if nv := sanEffort(cs.LatestEffort); nv != cs.LatestEffort {
		cs.LatestEffort = nv
		dirty = true
	}

	if len(cs.ModelUsage) > 0 {
		keys := make([]string, 0, len(cs.ModelUsage))
		for k := range cs.ModelUsage {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		rebuilt := make(map[string]hud.ModelTokenUsage, len(cs.ModelUsage))
		muDirty := false
		for _, k := range keys {
			nk := sanModel(k, "model")
			if nk != k {
				muDirty = true
			}
			if nk == "" {
				muDirty = true
				continue
			}
			if prev, exists := rebuilt[nk]; exists {
				rebuilt[nk] = prev.Add(cs.ModelUsage[k])
			} else {
				rebuilt[nk] = cs.ModelUsage[k]
			}
		}
		if muDirty {
			cs.ModelUsage = rebuilt
			dirty = true
		}
	}

	for i := range cs.AgyStepResponses {
		if nv := sanModel(cs.AgyStepResponses[i].Model, "model"); nv != cs.AgyStepResponses[i].Model {
			cs.AgyStepResponses[i].Model = nv
			dirty = true
		}
	}

	if len(cs.ActiveTools) > 0 {
		rebuilt := make(map[string]hud.ToolChip, len(cs.ActiveTools))
		atDirty := false
		for k, chip := range cs.ActiveTools {
			nk := sanToolID(k)
			nid := sanToolID(chip.ID)
			if nid == "" {
				nid = nk
			}
			nname := sanToolName(chip.Name, chip.IsMCP, chip.Category)
			ntarget := layout.RedactSensitive(chip.Target)
			if nk != k || nid != chip.ID || nname != chip.Name || ntarget != chip.Target {
				atDirty = true
			}
			chip.ID = nid
			chip.Name = nname
			chip.Target = ntarget
			if nk != "" {
				rebuilt[nk] = chip
			}
		}
		if atDirty {
			cs.ActiveTools = rebuilt
			dirty = true
		}
	}

	for i := range cs.RecentCompleted {
		chip := &cs.RecentCompleted[i]
		nid := sanToolID(chip.ID)
		nname := sanToolName(chip.Name, chip.IsMCP, chip.Category)
		ntarget := layout.RedactSensitive(chip.Target)
		if nid != chip.ID || nname != chip.Name || ntarget != chip.Target {
			chip.ID = nid
			chip.Name = nname
			chip.Target = ntarget
			dirty = true
		}
	}

	for i := range cs.SeenCompletedIDs {
		if nid := sanToolID(cs.SeenCompletedIDs[i]); nid != cs.SeenCompletedIDs[i] {
			cs.SeenCompletedIDs[i] = nid
			dirty = true
		}
	}

	if len(cs.AgentIDIndex) > 0 {
		rebuilt := make(map[string]int, len(cs.AgentIDIndex))
		agDirty := false
		for k, idx := range cs.AgentIDIndex {
			nk := sanToolID(k)
			if nk != k {
				agDirty = true
			}
			if nk != "" {
				rebuilt[nk] = idx
			}
		}
		if agDirty {
			cs.AgentIDIndex = rebuilt
			dirty = true
		}
	}

	for i := range cs.AgentRoles {
		if nr := layout.RedactSensitive(cs.AgentRoles[i]); nr != cs.AgentRoles[i] {
			cs.AgentRoles[i] = nr
			dirty = true
		}
	}
	for i := range cs.AgentItems {
		if nr := layout.RedactSensitive(cs.AgentItems[i].Role); nr != cs.AgentItems[i].Role {
			cs.AgentItems[i].Role = nr
			dirty = true
		}
	}
	for i := range cs.TodoItems {
		if nt := layout.RedactSensitive(cs.TodoItems[i].Text); nt != cs.TodoItems[i].Text {
			cs.TodoItems[i].Text = nt
			dirty = true
		}
	}

	if len(cs.MCPUsedServers) > 0 {
		seen := make(map[string]struct{}, len(cs.MCPUsedServers))
		rebuilt := make([]string, 0, len(cs.MCPUsedServers))
		mcpDirty := false
		for _, raw := range cs.MCPUsedServers {
			s := layout.RedactMCPServerName(raw)
			if s == "" || strings.EqualFold(s, "agent-hud") {
				mcpDirty = true
				continue
			}
			if s != raw {
				mcpDirty = true
			}
			if _, dup := seen[s]; dup {
				mcpDirty = true
				continue
			}
			seen[s] = struct{}{}
			rebuilt = append(rebuilt, s)
			if len(rebuilt) >= maxMCPUsedServers {
				if len(cs.MCPUsedServers) > maxMCPUsedServers {
					mcpDirty = true
				}
				break
			}
		}
		if mcpDirty {
			cs.MCPUsedServers = rebuilt
			dirty = true
		}
	}

	if len(cs.AnonQueues) > 0 {
		rebuilt := make(map[string][]string, len(cs.AnonQueues))
		aqDirty := false
		for k, q := range cs.AnonQueues {
			nk := k
			if !reValidAnonKey.MatchString(k) {
				nk = layout.AnonToolCorrKey(k)
				aqDirty = true
			}
			if nk == "" {
				aqDirty = true
				continue
			}
			var cleanQ []string
			for _, id := range q {
				if reValidAnonToolID.MatchString(id) {
					cleanQ = append(cleanQ, id)
				} else {
					aqDirty = true
				}
			}
			if len(cleanQ) > 0 {
				rebuilt[nk] = append(rebuilt[nk], cleanQ...)
			} else {
				aqDirty = true
			}
		}
		if aqDirty {
			cs.AnonQueues = rebuilt
			dirty = true
		}
	}

	if ct := cs.ClaudeTrack; ct != nil {
		if len(ct.APIRequests) > 0 {
			rebuilt := make(map[string]int64, len(ct.APIRequests))
			rDirty := false
			for k, ts := range ct.APIRequests {
				nk := sanCID(k)
				if nk != k {
					rDirty = true
				}
				if nk != "" {
					rebuilt[nk] = ts
				}
			}
			if rDirty {
				ct.APIRequests = rebuilt
				dirty = true
			}
		}
		for i := range ct.APIRequestOrder {
			if nk := sanCID(ct.APIRequestOrder[i]); nk != ct.APIRequestOrder[i] {
				ct.APIRequestOrder[i] = nk
				dirty = true
			}
		}
		if len(ct.Messages) > 0 {
			rebuilt := make(map[string]*claudeTrackedMsg, len(ct.Messages))
			mDirty := false
			for k, msg := range ct.Messages {
				if msg == nil {
					mDirty = true
					continue
				}
				nk := sanCID(k)
				nkey := sanCID(msg.Key)
				if nkey == "" {
					nkey = nk
				}
				nmodel := sanModel(msg.Model, "model")
				if nk != k || nkey != msg.Key || nmodel != msg.Model {
					mDirty = true
				}
				msg.Key = nkey
				msg.Model = nmodel
				if nk != "" {
					rebuilt[nk] = msg
				}
			}
			if mDirty {
				ct.Messages = rebuilt
				dirty = true
			}
		}
		for i := range ct.MessageOrder {
			if nk := sanCID(ct.MessageOrder[i]); nk != ct.MessageOrder[i] {
				ct.MessageOrder[i] = nk
				dirty = true
			}
		}
		if len(ct.Aliases) > 0 {
			rebuilt := make(map[string]string, len(ct.Aliases))
			aDirty := false
			for k, v := range ct.Aliases {
				nk := sanCID(k)
				nv := sanCID(v)
				if nk != k || nv != v {
					aDirty = true
				}
				if nk != "" && nv != "" {
					rebuilt[nk] = nv
				}
			}
			if aDirty {
				ct.Aliases = rebuilt
				dirty = true
			}
		}
	}

	if cx := cs.Codex; cx != nil {
		if nv := sanCID(cx.SessionMetaID); nv != cx.SessionMetaID {
			cx.SessionMetaID = nv
			dirty = true
		}
		if nv := sanCID(cx.CurrentTurnID); nv != cx.CurrentTurnID {
			cx.CurrentTurnID = nv
			dirty = true
		}
		for i := range cx.SeenResponseIDs {
			if nv := sanCID(cx.SeenResponseIDs[i]); nv != cx.SeenResponseIDs[i] {
				cx.SeenResponseIDs[i] = nv
				dirty = true
			}
		}
		if nv := sanModel(cx.ModelProvider, "provider"); nv != cx.ModelProvider {
			cx.ModelProvider = nv
			dirty = true
		}
		if nv := sanModel(cx.CurrentModel, "model"); nv != cx.CurrentModel {
			cx.CurrentModel = nv
			dirty = true
		}
		if len(cx.TurnOpenTools) > 0 {
			rebuilt := make(map[string]int64, len(cx.TurnOpenTools))
			tDirty := false
			for k, ts := range cx.TurnOpenTools {
				nk := sanToolID(k)
				if nk != k {
					tDirty = true
				}
				if nk != "" {
					rebuilt[nk] = ts
				}
			}
			if tDirty {
				cx.TurnOpenTools = rebuilt
				dirty = true
			}
		}
	}

	cs.CorrelationEncodingVersion = cursorCorrelationEncodingVer
	cs.SanitizationVersion = cursorSanitizationVer
	return dirty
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
	// Reject mismatched Codex rollout thread files without polluting state.
	if cs.Codex != nil && cs.Codex.SessionMismatch {
		return
	}
	if cs.SourceGen > 0 {
		state.SourceGen = cs.SourceGen
	}
	state.SourceGenUnanchored = cs.SourceGenUnanchored

	uncachedIn := maxInt64(0, cs.InputTokens+sub.inTokens)
	totalOut := maxInt64(0, cs.OutputTokens+sub.outTokens)
	cacheRead := maxInt64(0, cs.CacheReadTokens)
	cacheWrite := maxInt64(0, cs.CacheWriteTokens)
	reasoning := maxInt64(0, cs.ReasoningTokens)
	totalIn := uncachedIn + cacheRead + cacheWrite
	totalAll := totalIn + totalOut

	// Compute unified SpeedInfo from recorded samples & in-flight state.
	var speedInfo *hud.SpeedInfo
	if len(cs.SpeedSamples) > 0 || cs.InFlightStartMs > 0 {
		speedInfo = hud.ComputeSpeedSummary(cs.SpeedSamples, nil, cs.InFlightStartMs, now.UnixMilli())
	}
	if speedInfo != nil {
		state.Speed = speedInfo
	}

	// Populate 10-dim dual-bucket ModelUsage.
	if len(cs.ModelUsage) > 0 {
		mu := make(map[string]hud.ModelTokenUsage, len(cs.ModelUsage))
		for k, v := range cs.ModelUsage {
			mu[k] = v
		}
		state.ModelUsage = mu
	}

	// Backfill Claude cost-state if present and host didn't already report higher-trust cost.
	if cs.ClaudeCostState != nil && cs.ClaudeCostState.Present && !cs.ClaudeCostState.HasUnknownModelCost && cs.ClaudeCostState.TotalCostUSD > 0 {
		if state.Cost == nil || !state.Cost.HasSession {
			if state.Cost == nil {
				state.Cost = &hud.CostInfo{}
			}
			state.Cost.SessionUSD = cs.ClaudeCostState.TotalCostUSD
			state.Cost.HasSession = true
			state.Cost.Source = "host"
			state.Cost.TrustTier = 3
		}
	}

	if totalAll > 0 || cacheRead > 0 || cacheWrite > 0 || reasoning > 0 || cs.LastSpeedTokSec > 0 || (speedInfo != nil && speedInfo.CurrentTokSec > 0) {
		if state.Tokens == nil {
			state.Tokens = &hud.TokenStats{}
		}
		dstCache := state.Tokens.CacheRead + state.Tokens.CacheWrite
		srcCache := cacheRead + cacheWrite
		if totalAll > state.Tokens.Total ||
			(totalAll == state.Tokens.Total && (srcCache >= dstCache || !state.Tokens.HasUncachedInput)) {
			state.Tokens.UncachedInput = uncachedIn
			state.Tokens.HasUncachedInput = true
			state.Tokens.Input = totalIn
			state.Tokens.Output = totalOut
			state.Tokens.CacheRead = cacheRead
			state.Tokens.CacheWrite = cacheWrite
			state.Tokens.Reasoning = reasoning
			state.Tokens.Total = totalAll
			state.Tokens.CacheHot = false
			state.Tokens.CacheRatio = nil
			if cacheRead > 0 && totalIn > 0 {
				pct := float64(cacheRead) * 100.0 / float64(totalIn)
				if pct > 100 {
					pct = 100
				}
				state.Tokens.CacheHot = true
				state.Tokens.CacheRatio = &hud.MetricRatio{
					Used:    cacheRead,
					Limit:   totalIn,
					UsedPct: pct,
					HasPct:  true,
				}
			}
		}
		if cs.TurnDelta > 0 {
			state.Tokens.TurnDelta = cs.TurnDelta
		}
		if speedInfo != nil && speedInfo.CurrentTokSec > 0 {
			state.Tokens.SpeedTokSec = speedInfo.CurrentTokSec
		} else if cs.LastSpeedTokSec > 0 {
			state.Tokens.SpeedTokSec = cs.LastSpeedTokSec
		}
	}

	// Populate Codex rollout context & full-prefix SHA-256 continuity anchor.
	if cs.Codex != nil || strings.EqualFold(state.HostID, "codex") {
		rolloutModel := cs.LatestContextModel
		if rolloutModel == "" && cs.Codex != nil {
			rolloutModel = cs.Codex.CurrentModel
		}
		if rolloutModel == "" {
			rolloutModel = cs.LatestModel
		}
		state.RolloutContextUsed = cs.LatestContextUsed
		state.RolloutContextLimit = cs.LatestContextLimit
		state.RolloutContextEstimated = cs.LatestContextEstimated
		state.RolloutContextModel = rolloutModel
		state.RolloutContextCompactions = cs.Compactions
		state.RolloutContextOffset = cs.Offset
		state.RolloutPrefixFullSHA256 = cs.FullPrefixSHA256
		if cs.LatestContextUsed > 0 || cs.LatestContextLimit > 0 || cs.Compactions > 0 || cs.Offset > 0 {
			state.HasRolloutContext = true
		}
	}

	// Agy BYOM detection from transcript PLANNER_RESPONSE.
	if cs.SawBYOM && strings.EqualFold(state.HostID, "agy") {
		state.BillingMode = "api"
		state.Quotas = nil
	}

	// Independently expose Agy transcript context numerator & model attribution for mergeCollectorResult / SWR.
	if strings.EqualFold(state.HostID, "agy") && cs.LatestContextUsed > 0 {
		state.TranscriptContextUsed = cs.LatestContextUsed
		state.TranscriptContextModel = cs.LatestContextModel
		state.TranscriptContextEstimated = cs.LatestContextEstimated
	}

	// Context window backfill when Used is unknown/missing or Limit is missing.
	// Explicit host 0% or explicit host 0 tokens blocks old transcript backfill.
	isExplicitHostZero := (state.Context.HasHostUsed && state.Context.Used == 0) ||
		(state.Context.HasHostUsedPct && state.Context.HostUsedPct == 0) ||
		(state.Context.HasPct && state.Context.PctSource == "host" && state.Context.UsedPct == 0)
	usedBackfilled := false
	if strings.EqualFold(state.HostID, "codex") && cs.LatestContextEstimated && cs.LatestContextUsed > 0 &&
		(state.Context.Used == 0 || state.Context.UsedUnknown) {
		curModel := strings.TrimSpace(state.Model.ID)
		if curModel == "" || cs.LatestContextModel == "" || strings.EqualFold(curModel, cs.LatestContextModel) {
			state.Context.Used = cs.LatestContextUsed
			state.Context.UsedUnknown = false
			state.Context.Estimated = true
			state.Context.HasHostUsed = true
			usedBackfilled = true
		}
	} else if strings.EqualFold(state.HostID, "agy") {
		if !isExplicitHostZero && !state.Context.HasHostUsed &&
			(state.Context.UsedUnknown || (state.Context.Used == 0 && !state.Context.HasPct)) &&
			cs.LatestContextUsed > 0 &&
			hud.IsAgyModelCompatible(state.Model.ID, state.Model.DisplayName, cs.LatestContextModel) {
			state.Context.Used = cs.LatestContextUsed
			state.Context.UsedUnknown = false
			state.Context.Estimated = cs.LatestContextEstimated
			state.Context.UsedSource = "transcript"
			state.Context.TranscriptModelFamily = hud.CanonicalAgyModelFamily(cs.LatestContextModel)
			usedBackfilled = true
		}
	} else if !isExplicitHostZero && (state.Context.UsedUnknown || (state.Context.Used == 0 && !state.Context.HasPct)) && cs.LatestContextUsed > 0 {
		state.Context.Used = cs.LatestContextUsed
		state.Context.UsedUnknown = false
		state.Context.Estimated = cs.LatestContextEstimated
		usedBackfilled = true
	}
	limitBackfilled := false
	if state.Context.Limit == 0 && cs.LatestContextLimit > 0 {
		state.Context.Limit = cs.LatestContextLimit
		state.Context.HasLimit = true
		state.Context.LimitSource = "host"
		if strings.EqualFold(state.HostID, "codex") {
			if state.HostContextHints == nil {
				state.HostContextHints = &hud.HostContextHints{}
			}
			state.HostContextHints.CodexWindowIsUsable = true
		}
		limitBackfilled = true
	}
	if state.Context.Limit == 0 && state.Context.Used > 0 && !state.Context.UsedUnknown {
		modelForLimit := strings.TrimSpace(state.Model.ID)
		if modelForLimit == "" {
			modelForLimit = cs.LatestModel
		}
		if lim := hud.DefaultContextWindow(modelForLimit); lim > 0 {
			state.Context.Limit = lim
			state.Context.HasLimit = true
			state.Context.LimitSource = "builtin"
			limitBackfilled = true
		}
	}
	if state.Context.Limit > 0 && state.Context.Used > 0 && !state.Context.UsedUnknown && (!state.Context.HasPct || usedBackfilled || (limitBackfilled && state.Context.PctSource != "host")) {
		pct := float64(state.Context.Used) * 100.0 / float64(state.Context.Limit)
		if pct > 100 {
			pct = 100
		}
		state.Context.UsedPct = math.Round(pct*10) / 10
		state.Context.HasPct = true
		state.Context.PctSource = "derived"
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

	if cs.MCPErrors > 0 || len(cs.MCPUsedServers) > 0 {
		if state.MCP == nil {
			state.MCP = &hud.MCPInfo{}
		}
		if cs.MCPErrors > 0 {
			state.MCP.ErrorCount += cs.MCPErrors
		}
		if len(cs.MCPUsedServers) > 0 {
			state.MCP.UsedServers = append([]string(nil), cs.MCPUsedServers...)
		}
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
		srv := layout.RedactMCPServerName(extractField(input, "ServerName", "serverName", "server_name", "server"))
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
		srv = layout.RedactMCPServerName(srv)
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
		srv = layout.RedactMCPServerName(srv)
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
