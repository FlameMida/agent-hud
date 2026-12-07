package mcp

import "encoding/json"

const (
	// ResourceURI is the Codex statusline resource URI advertised by agent-hud mcp.
	ResourceURI = "ui://agent-hud/footer"
	// ToolName is the stable discovery tool name advertised in tools/list.
	ToolName = "statusline"
	// ToolTitle is the human-readable picker label shown in Codex /statusline.
	ToolTitle = "Agent HUD"
	// DefaultProtocolVersion is the MCP protocol version negotiated by default.
	DefaultProtocolVersion = "2025-06-18"
	// CodexStateMetaKey is the params._meta key carrying Codex's StatuslineState snapshot.
	CodexStateMetaKey = "com.openai/codex-statusline-state"
)

const (
	codeParseError     = -32700
	codeInvalidRequest = -32600
	codeMethodNotFound = -32601
	codeInvalidParams  = -32602
)

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (e *rpcError) Error() string {
	return e.Message
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

var statuslineToolDescriptor = map[string]any{
	"name":        ToolName,
	"title":       ToolTitle,
	"description": "Show the modular Agent HUD statusline in the Codex footer.",
	"inputSchema": map[string]any{
		"type":       "object",
		"properties": map[string]any{},
	},
	"_meta": map[string]any{
		"openai/ui": map[string]any{
			"entrypoints": []map[string]any{
				{
					"type":        "statusline",
					"resourceUri": ResourceURI,
				},
			},
		},
	},
}
