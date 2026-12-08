package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"sync"
	"time"

	"github.com/FlameMida/agent-hud/internal/port"
)

const (
	// DefaultRenderTimeout leaves ample headroom inside Codex CLI's 1-second hard read timeout.
	DefaultRenderTimeout = 550 * time.Millisecond
	maxFrameBytes        = 4 << 20 // 4 MiB per NDJSON request line
)

var errFrameTooLarge = errors.New("frame exceeds maximum size")

// Options configures the stdio MCP server.
type Options struct {
	Version       string
	Render        port.RenderUseCase
	Ledger        port.LedgerStore
	BaseEnv       map[string]string
	RenderTimeout time.Duration
	NowFn         func() time.Time
}

// Server serves Codex custom statusline MCP JSON-RPC 2.0 requests over newline-delimited stdio.
type Server struct {
	opts  Options
	wmu   sync.Mutex
	nowFn func() time.Time
}

// NewServer constructs a stdio MCP server.
func NewServer(opts Options) *Server {
	if opts.Version == "" {
		opts.Version = "1.0.0"
	}
	if opts.RenderTimeout <= 0 {
		opts.RenderTimeout = DefaultRenderTimeout
	}
	nowFn := opts.NowFn
	if nowFn == nil {
		nowFn = time.Now
	}
	return &Server{
		opts:  opts,
		nowFn: nowFn,
	}
}

// Serve runs the NDJSON JSON-RPC 2.0 loop until stdin EOF or context cancellation,
// strictly writing only JSON-RPC response lines to w and flushing LedgerStore on exit.
func (s *Server) Serve(ctx context.Context, r io.Reader, w io.Writer) error {
	defer func() {
		if s.opts.Ledger != nil {
			_ = s.opts.Ledger.Flush(s.nowFn())
		}
	}()

	if r == nil || w == nil {
		return nil
	}

	type lineResult struct {
		line             []byte
		err              error
		eofAfterOversize bool
	}
	serveDone := make(chan struct{})
	defer close(serveDone)

	linesCh := make(chan lineResult, 1)
	go func() {
		defer close(linesCh)
		br := bufio.NewReaderSize(r, 64*1024)
		for {
			line, eofAfter, err := readBoundedLine(br, maxFrameBytes)
			select {
			case linesCh <- lineResult{line: line, err: err, eofAfterOversize: eofAfter}:
			case <-ctx.Done():
				return
			case <-serveDone:
				return
			}
			if err != nil && (!errors.Is(err, errFrameTooLarge) || eofAfter) {
				return
			}
		}
	}()

	for {
		if ctx.Err() != nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return nil
		case res, ok := <-linesCh:
			if !ok {
				return nil
			}
			if ctx.Err() != nil {
				return nil
			}
			if errors.Is(res.err, errFrameTooLarge) {
				if wErr := s.writeResp(w, rpcResponse{
					JSONRPC: "2.0",
					ID:      json.RawMessage("null"),
					Error:   &rpcError{Code: codeParseError, Message: "Parse error: frame too large"},
				}); wErr != nil {
					return wErr
				}
				if res.eofAfterOversize {
					return nil
				}
				continue
			}
			if res.err != nil && !errors.Is(res.err, io.EOF) {
				return res.err
			}

			trimmed := bytes.TrimSpace(res.line)
			if len(trimmed) > 0 {
				if resp, shouldReply := s.handleLine(ctx, trimmed); shouldReply {
					if wErr := s.writeResp(w, resp); wErr != nil {
						return wErr
					}
				}
			}

			if errors.Is(res.err, io.EOF) {
				return nil
			}
		}
	}
}

func (s *Server) handleLine(ctx context.Context, raw []byte) (rpcResponse, bool) {
	if !json.Valid(raw) {
		return rpcResponse{
			JSONRPC: "2.0",
			ID:      json.RawMessage("null"),
			Error:   &rpcError{Code: codeParseError, Message: "Parse error"},
		}, true
	}
	var envelope map[string]json.RawMessage
	if err := json.Unmarshal(raw, &envelope); err != nil || envelope == nil {
		return rpcResponse{
			JSONRPC: "2.0",
			ID:      json.RawMessage("null"),
			Error:   &rpcError{Code: codeInvalidRequest, Message: "Invalid Request"},
		}, true
	}

	idRaw, hasID := envelope["id"]

	var method string
	if mRaw, ok := envelope["method"]; !ok || json.Unmarshal(mRaw, &method) != nil || method == "" {
		replyID := json.RawMessage("null")
		if hasID && len(bytes.TrimSpace(idRaw)) > 0 {
			replyID = bytes.Clone(bytes.TrimSpace(idRaw))
		}
		return rpcResponse{
			JSONRPC: "2.0",
			ID:      replyID,
			Error:   &rpcError{Code: codeInvalidRequest, Message: "Invalid Request"},
		}, true
	}

	// JSON-RPC 2.0 notifications omit "id" and MUST NOT receive a response.
	if !hasID {
		return rpcResponse{}, false
	}

	replyID := bytes.Clone(bytes.TrimSpace(idRaw))
	if len(replyID) == 0 {
		replyID = json.RawMessage("null")
	}

	result, rErr := s.dispatch(ctx, method, envelope["params"])
	if rErr != nil {
		return rpcResponse{
			JSONRPC: "2.0",
			ID:      replyID,
			Error:   rErr,
		}, true
	}
	return rpcResponse{
		JSONRPC: "2.0",
		ID:      replyID,
		Result:  result,
	}, true
}

func (s *Server) dispatch(ctx context.Context, method string, paramsRaw json.RawMessage) (any, *rpcError) {
	switch method {
	case "initialize":
		protoVer := DefaultProtocolVersion
		if len(paramsRaw) > 0 {
			var p struct {
				ProtocolVersion string `json:"protocolVersion"`
			}
			if json.Unmarshal(paramsRaw, &p) == nil && strings.TrimSpace(p.ProtocolVersion) != "" {
				protoVer = strings.TrimSpace(p.ProtocolVersion)
			}
		}
		return map[string]any{
			"protocolVersion": protoVer,
			"capabilities": map[string]any{
				"tools":     map[string]any{},
				"resources": map[string]any{},
			},
			"serverInfo": map[string]any{
				"name":    "agent-hud",
				"version": s.opts.Version,
			},
		}, nil

	case "ping":
		return map[string]any{}, nil

	case "tools/list":
		return map[string]any{
			"tools": []any{statuslineToolDescriptor},
		}, nil

	case "tools/call":
		var p struct {
			Name string `json:"name"`
		}
		if len(paramsRaw) == 0 || json.Unmarshal(paramsRaw, &p) != nil || p.Name != ToolName {
			return nil, &rpcError{Code: codeInvalidParams, Message: "Unknown tool name"}
		}
		return map[string]any{
			"content": []map[string]any{
				{
					"type": "text",
					"text": "The Agent HUD statusline resource is " + ResourceURI + ".",
				},
			},
		}, nil

	case "resources/list":
		return map[string]any{
			"resources": []map[string]any{
				{
					"name":     "footer",
					"uri":      ResourceURI,
					"mimeType": "application/json",
				},
			},
		}, nil

	case "resources/templates/list":
		return map[string]any{
			"resourceTemplates": []any{},
		}, nil

	case "resources/read":
		return s.handleResourceRead(ctx, paramsRaw)

	default:
		return nil, &rpcError{Code: codeMethodNotFound, Message: "Method not found"}
	}
}

func (s *Server) handleResourceRead(ctx context.Context, paramsRaw json.RawMessage) (any, *rpcError) {
	var p struct {
		URI  string          `json:"uri"`
		Meta json.RawMessage `json:"_meta"`
	}
	if len(paramsRaw) == 0 || json.Unmarshal(paramsRaw, &p) != nil {
		return nil, &rpcError{Code: codeInvalidParams, Message: "Invalid parameters"}
	}
	if p.URI != ResourceURI {
		return nil, &rpcError{Code: codeInvalidParams, Message: "Unknown resource URI"}
	}

	// Extract Codex StatuslineState snapshot gracefully: malformed/missing _meta MUST degrade
	// to empty state instead of returning a JSON-RPC error (which would stop Codex polling).
	stateJSON := []byte("{}")
	if len(bytes.TrimSpace(p.Meta)) > 0 {
		var metaObj map[string]json.RawMessage
		if json.Unmarshal(p.Meta, &metaObj) == nil && metaObj != nil {
			if rawState, ok := metaObj[CodexStateMetaKey]; ok {
				trimmed := bytes.TrimSpace(rawState)
				if len(trimmed) > 0 && trimmed[0] == '{' {
					stateJSON = trimmed
				}
			}
		}
	}

	text := s.renderSafe(ctx, stateJSON)
	return map[string]any{
		"contents": []map[string]any{
			{
				"uri":      ResourceURI,
				"mimeType": "application/json",
				"text":     text,
			},
		},
	}, nil
}

func (s *Server) renderSafe(ctx context.Context, stateJSON []byte) (resultText string) {
	resultText = "null"
	defer func() {
		if recover() != nil {
			resultText = "null"
		}
	}()

	if s.opts.Render == nil {
		return "null"
	}

	cwd := extractThreadCWD(stateJSON)
	effEnv := make(map[string]string, len(s.opts.BaseEnv)+1)
	for k, v := range s.opts.BaseEnv {
		effEnv[k] = v
	}
	if cwd != "" {
		effEnv["PWD"] = cwd
	} else {
		cwd = effEnv["PWD"]
	}

	renderCtx, cancel := context.WithTimeout(ctx, s.opts.RenderTimeout)
	defer cancel()

	out, err := s.opts.Render.Render(renderCtx, port.RenderRequest{
		HostID:   "codex",
		RawStdin: stateJSON,
		Env:      effEnv,
		CWD:      cwd,
		Format:   "uitree",
	})
	if err != nil {
		return "null"
	}
	trimmed := bytes.TrimSpace(out)
	if len(trimmed) == 0 || !json.Valid(trimmed) {
		return "null"
	}
	return string(trimmed)
}

func extractThreadCWD(stateJSON []byte) string {
	var probe struct {
		Thread *struct {
			Workspace *struct {
				CWD string `json:"cwd"`
			} `json:"workspace"`
		} `json:"thread"`
	}
	if json.Unmarshal(stateJSON, &probe) == nil && probe.Thread != nil && probe.Thread.Workspace != nil {
		return strings.TrimSpace(probe.Thread.Workspace.CWD)
	}
	return ""
}

func (s *Server) writeResp(w io.Writer, resp rpcResponse) error {
	data, err := json.Marshal(resp)
	if err != nil {
		return err
	}
	data = append(data, '\n')
	s.wmu.Lock()
	defer s.wmu.Unlock()
	_, err = w.Write(data)
	return err
}

func readBoundedLine(br *bufio.Reader, limit int) ([]byte, bool, error) {
	var buf []byte
	for {
		frag, err := br.ReadSlice('\n')
		if len(buf)+len(frag) > limit {
			eofAfter := err != nil && !errors.Is(err, bufio.ErrBufferFull)
			// Discard the remainder of the oversized line cleanly so subsequent requests still parse.
			if errors.Is(err, bufio.ErrBufferFull) {
				for {
					_, dErr := br.ReadSlice('\n')
					if !errors.Is(dErr, bufio.ErrBufferFull) {
						if dErr != nil {
							eofAfter = true
						}
						break
					}
				}
			}
			return nil, eofAfter, errFrameTooLarge
		}
		buf = append(buf, frag...)
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		return buf, false, err
	}
}
