package app

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/FlameMida/agent-hud/internal/domain/layout"
	"github.com/FlameMida/agent-hud/internal/port"
)

var (
	hookRespEmptyJSON = []byte("{}\n")
	hookRespAgyAllow  = []byte("{\"decision\":\"allow\"}\n")
)

// HookService parses allowlisted Claude/Agy hook stdin events, redacts targets via layout.RedactSensitive,
// updates HookEventStore, and returns strict host/event-compliant protojson bytes.
type HookService struct {
	store port.HookEventStore
	nowFn func() time.Time
}

// NewHookService creates a HookService with injected HookEventStore and clock.
func NewHookService(store port.HookEventStore, nowFn func() time.Time) *HookService {
	if nowFn == nil {
		nowFn = time.Now
	}
	return &HookService{
		store: store,
		nowFn: nowFn,
	}
}

// HookResponseBytes returns the strictly valid single-line protojson response required by hostID and event.
// Agy PreToolUse/Stop require {"decision":"allow"}\n; all other Agy and Claude events return {}\n.
func HookResponseBytes(hostID, event string) []byte {
	h := strings.ToLower(strings.TrimSpace(hostID))
	ev := normalizeHookEventSlug(event)
	if h == "agy" && (ev == "pre-tool" || ev == "stop") {
		return hookRespAgyAllow
	}
	return hookRespEmptyJSON
}

// Handle processes one hook invocation and ALWAYS returns valid protojson bytes (never an error).
func (s *HookService) Handle(_ context.Context, hostID, event string, rawStdin []byte) []byte {
	host := strings.ToLower(strings.TrimSpace(hostID))
	evSlug := normalizeHookEventSlug(event)
	resp := HookResponseBytes(host, evSlug)

	if s == nil || s.store == nil || (host != "claude" && host != "agy") || evSlug == "" {
		return resp
	}
	if len(strings.TrimSpace(string(rawStdin))) == 0 {
		return resp
	}

	now := s.nowFn()
	var parsed port.HookEvent
	var ok bool
	switch host {
	case "claude":
		parsed, ok = parseClaudeHookAllowlist(evSlug, rawStdin, now)
	case "agy":
		parsed, ok = parseAgyHookAllowlist(evSlug, rawStdin, now)
	}
	if !ok {
		return resp
	}
	_ = s.store.Apply(parsed, now)
	return resp
}

func normalizeHookEventSlug(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "pre-tool", "pretooluse":
		return "pre-tool"
	case "post-tool", "posttooluse":
		return "post-tool"
	case "post-tool-failure", "posttoolusefailure":
		return "post-tool-failure"
	case "permission", "permissionrequest":
		return "permission"
	case "subagent-start", "subagentstart":
		return "subagent-start"
	case "subagent-stop", "subagentstop":
		return "subagent-stop"
	case "user-prompt", "userpromptsubmit":
		return "user-prompt"
	case "stop":
		return "stop"
	case "session-start", "sessionstart":
		return "session-start"
	case "pre-invocation", "preinvocation":
		return "pre-invocation"
	case "post-invocation", "postinvocation":
		return "post-invocation"
	default:
		return ""
	}
}

type claudeHookPayload struct {
	SessionID      string         `json:"session_id"`
	CWD            string         `json:"cwd"`
	TranscriptPath string         `json:"transcript_path"`
	HookEventName  string         `json:"hook_event_name"`
	ToolName       string         `json:"tool_name"`
	ToolUseID      string         `json:"tool_use_id"`
	ToolInput      map[string]any `json:"tool_input"`
	IsError        bool           `json:"is_error"`
	AgentID        string         `json:"agent_id"`
	AgentType      string         `json:"agent_type"`
	SubagentType   string         `json:"subagent_type"`
}

func parseClaudeHookAllowlist(evSlug string, raw []byte, now time.Time) (port.HookEvent, bool) {
	var p claudeHookPayload
	if json.Unmarshal(raw, &p) != nil {
		return port.HookEvent{}, false
	}
	sid := strings.TrimSpace(p.SessionID)
	if sid == "" {
		return port.HookEvent{}, false
	}
	if evSlug == "" {
		evSlug = normalizeHookEventSlug(p.HookEventName)
	}
	if evSlug == "" {
		return port.HookEvent{}, false
	}

	toolName, isMCP, cat := classifyHookToolName(p.ToolName, p.ToolInput)
	target := extractRedactedTarget(p.ToolInput)
	agentRole := strings.TrimSpace(p.AgentType)
	if agentRole == "" {
		agentRole = strings.TrimSpace(p.SubagentType)
	}
	if agentRole == "" {
		agentRole = extractRedactedTargetByKeys(p.ToolInput, "subagent_type", "role", "description")
	}
	agentRole = layout.RedactSensitive(agentRole)

	return port.HookEvent{
		HostID:               "claude",
		SessionID:            sid,
		Event:                evSlug,
		TimestampUnixMs:      now.UnixMilli(),
		IdentifiersSanitized: true,
		ToolID:               layout.SanitizeExternalToolCallID(p.ToolUseID),
		ToolName:             toolName,
		Target:               target,
		Category:             cat,
		IsMCP:                isMCP,
		HasError:             p.IsError || evSlug == "post-tool-failure",
		AgentID:              layout.SanitizeExternalToolCallID(p.AgentID),
		AgentRole:            agentRole,
		CWD:                  strings.TrimSpace(p.CWD),
		TranscriptPath:       strings.TrimSpace(p.TranscriptPath),
	}, true
}

type agyHookPayload struct {
	ConversationID  string          `json:"conversationId"`
	SessionID       string          `json:"session_id"`
	CWD             string          `json:"cwd"`
	TranscriptPath  string          `json:"transcriptPath"`
	ModelName       string          `json:"modelName"`
	HookEventName   string          `json:"hookEventName"`
	FullyIdle       *bool           `json:"fullyIdle"`
	InvocationNum   *int            `json:"invocationNum"`
	InitialNumSteps *int            `json:"initialNumSteps"`
	StepIdx         *int            `json:"stepIdx"`
	Error           json.RawMessage `json:"error"`
	ToolCall        *struct {
		ID   string         `json:"id"`
		Name string         `json:"name"`
		Args map[string]any `json:"args"`
	} `json:"toolCall"`
}

func parseAgyHookAllowlist(evSlug string, raw []byte, now time.Time) (port.HookEvent, bool) {
	var p agyHookPayload
	if json.Unmarshal(raw, &p) != nil {
		return port.HookEvent{}, false
	}
	sid := strings.TrimSpace(p.ConversationID)
	if sid == "" {
		sid = strings.TrimSpace(p.SessionID)
	}
	if sid == "" {
		return port.HookEvent{}, false
	}
	if evSlug == "" {
		evSlug = normalizeHookEventSlug(p.HookEventName)
	}
	if evSlug == "" {
		return port.HookEvent{}, false
	}

	var toolID, toolName, target, cat string
	var isMCP bool
	if p.ToolCall != nil {
		toolID = strings.TrimSpace(p.ToolCall.ID)
		toolName, isMCP, cat = classifyHookToolName(p.ToolCall.Name, p.ToolCall.Args)
		target = extractRedactedTarget(p.ToolCall.Args)
	}

	hasError := hasTruthyJSONError(p.Error)
	return port.HookEvent{
		HostID:               "agy",
		SessionID:            sid,
		Event:                evSlug,
		TimestampUnixMs:      now.UnixMilli(),
		IdentifiersSanitized: true,
		ToolID:               layout.SanitizeExternalToolCallID(toolID),
		ToolName:             toolName,
		Target:               target,
		Category:             cat,
		IsMCP:                isMCP,
		HasError:             hasError,
		FullyIdle:            p.FullyIdle,
		CWD:                  strings.TrimSpace(p.CWD),
		TranscriptPath:       strings.TrimSpace(p.TranscriptPath),
		ModelName:            strings.TrimSpace(p.ModelName),
		InvocationNum:        p.InvocationNum,
		InitialNumSteps:      p.InitialNumSteps,
		StepIdx:              p.StepIdx,
	}, true
}

func classifyHookToolName(rawName string, args map[string]any) (displayName string, isMCP bool, category string) {
	name := strings.TrimSpace(rawName)
	low := strings.ToLower(name)
	if low == "" {
		return "", false, "tool"
	}

	// Agy call_mcp_tool -> extract ServerName from allowlisted args.
	if low == "call_mcp_tool" {
		srv := extractStringField(args, "ServerName", "serverName", "server_name", "server")
		srv = layout.RedactMCPServerName(srv)
		if srv != "" {
			return "mcp:" + srv, true, "mcp"
		}
		return "mcp", true, "mcp"
	}

	// Standard Claude/Codex/Agy mcp__<server>__<tool>.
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

	// Agy mcp_<server>_<tool> prefix.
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

	// Subagent invocation tools map strictly to the "agent" category (mutually exclusive with "tool"/"mcp").
	if low == "agent" || low == "task" || low == "invoke_subagent" || low == "subagent" {
		role := extractStringField(args, "Role", "role", "subagent_type", "TypeName", "typeName")
		role = layout.RedactSensitive(role)
		if role != "" {
			return role, false, "agent"
		}
		return layout.RedactSensitive(name), false, "agent"
	}

	return layout.RedactSensitive(name), false, "tool"
}

func extractRedactedTarget(args map[string]any) string {
	return extractRedactedTargetByKeys(args,
		"CommandLine", "command", "cmd",
		"Path", "file_path", "path", "TargetFile", "AbsolutePath", "SearchPath",
		"pattern", "Query", "query", "Url", "url", "ToolName", "description",
	)
}

func extractRedactedTargetByKeys(args map[string]any, keys ...string) string {
	val := extractStringField(args, keys...)
	if val == "" {
		return ""
	}
	return layout.RedactSensitive(val)
}

func extractStringField(m map[string]any, keys ...string) string {
	if len(m) == 0 {
		return ""
	}
	for _, k := range keys {
		if v, ok := m[k]; ok {
			if s, ok := v.(string); ok && strings.TrimSpace(s) != "" {
				return strings.TrimSpace(s)
			}
		}
	}
	return ""
}

func hasTruthyJSONError(raw json.RawMessage) bool {
	s := strings.TrimSpace(string(raw))
	if s == "" || s == "null" || s == "false" || s == `""` || s == "{}" || s == "0" {
		return false
	}
	return true
}
