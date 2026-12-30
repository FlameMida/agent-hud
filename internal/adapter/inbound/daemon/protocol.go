package daemon

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
)

const (
	// ProtocolVersion is the NDJSON companion daemon wire protocol version.
	ProtocolVersion = 1
	// MaxLineBytes bounds a single NDJSON line to 1 MiB to prevent memory amplification DoS.
	MaxLineBytes = 1 << 20
)

// Request is an inbound NDJSON request envelope.
type Request struct {
	ID          string            `json:"id,omitempty"`
	RequestID   string            `json:"requestId,omitempty"`
	Type        string            `json:"type"`
	Protocol    int               `json:"protocol,omitempty"`
	Host        string            `json:"host,omitempty"`
	SessionID   string            `json:"sessionId,omitempty"`
	ClientPID   int               `json:"clientPid,omitempty"`
	Width       int               `json:"width,omitempty"`
	CWD         string            `json:"cwd,omitempty"`
	ConfigPath  string            `json:"configPath,omitempty"`
	Offline     *bool             `json:"offline,omitempty"`
	GatewayHost string            `json:"gatewayHost,omitempty"`
	Env         map[string]string `json:"env,omitempty"`
	Payload     json.RawMessage   `json:"payload,omitempty"`
}

// HelloResponse replies to a "hello" handshake request.
type HelloResponse struct {
	ID                   string   `json:"id,omitempty"`
	Type                 string   `json:"type"`
	Protocol             int      `json:"protocol"`
	Version              string   `json:"version"`
	PID                  int      `json:"pid"`
	InstanceID           string   `json:"instanceId,omitempty"`
	CacheDirHash         string   `json:"cacheDirHash,omitempty"`
	Capabilities         []string `json:"capabilities"`
	SessionStateRevision uint64   `json:"sessionStateRevision,omitempty"`
	SessionSourceGen     uint64   `json:"sessionSourceGen,omitempty"`
	SessionLeafEntryID   string   `json:"sessionLeafEntryId,omitempty"`
}

// RenderResponse replies to a "render" request with pre-rendered sanitized ANSI lines
// and optional transient activity expiry and session revision metadata.
type RenderResponse struct {
	ID                            string               `json:"id,omitempty"`
	Type                          string               `json:"type"`
	OK                            bool                 `json:"ok"`
	Lines                         []string             `json:"lines"`
	Width                         int                  `json:"width"`
	ElapsedMs                     int64                `json:"elapsedMs"`
	HudNormalHeight               int                  `json:"hudNormalHeight,omitempty"`
	HudHasNotice                  bool                 `json:"hudHasNotice,omitempty"`
	HudLineRoles                  []string             `json:"hudLineRoles,omitempty"`
	NextActivityExpiryUnixMs      int64                `json:"nextActivityExpiryUnixMs,omitempty"`
	SessionStateRevision          uint64               `json:"sessionStateRevision,omitempty"`
	SessionSourceGen              uint64               `json:"sessionSourceGen,omitempty"`
	SessionLeafEntryID            string               `json:"sessionLeafEntryId,omitempty"`
	SessionRevisionResyncNeeded   bool                 `json:"sessionRevisionResyncNeeded,omitempty"`
	SessionMigrationPrefixTargets map[string][10]int64 `json:"sessionMigrationPrefixTargets,omitempty"`
	SessionAccountingVersion      int                  `json:"sessionAccountingVersion,omitempty"`
}

// OKResponse acknowledges a control request (such as graceful "shutdown") before acting on it.
type OKResponse struct {
	ID   string `json:"id,omitempty"`
	Type string `json:"type"`
}

// PongResponse replies to a "ping" health/status probe.
type PongResponse struct {
	ID                string `json:"id,omitempty"`
	Type              string `json:"type"`
	Version           string `json:"version"`
	PID               int    `json:"pid"`
	CacheDirHash      string `json:"cacheDirHash,omitempty"`
	ActiveConnections int64  `json:"activeConnections"`
	UptimeSec         int64  `json:"uptimeSec"`
}

// ErrorResponse signals a protocol or validation failure without dropping healthy peers.
type ErrorResponse struct {
	ID      string `json:"id,omitempty"`
	Type    string `json:"type"`
	Code    string `json:"code"`
	Message string `json:"message"`
}

// readBoundedLine reads a single '\n'-delimited line capped strictly at maxBytes without
// buffering unbounded data in memory. If a line exceeds maxBytes, oversized is true.
func readBoundedLine(r *bufio.Reader, maxBytes int) (line []byte, oversized bool, err error) {
	var buf bytes.Buffer
	for {
		frag, rErr := r.ReadSlice('\n')
		if errors.Is(rErr, bufio.ErrBufferFull) {
			if buf.Len()+len(frag) > maxBytes {
				return nil, true, nil
			}
			buf.Write(frag)
			continue
		}
		if len(frag) > 0 {
			if buf.Len()+len(frag) > maxBytes {
				return nil, true, nil
			}
			buf.Write(frag)
		}
		if rErr != nil {
			if errors.Is(rErr, io.EOF) && buf.Len() > 0 {
				return bytes.TrimRight(buf.Bytes(), "\r\n"), false, nil
			}
			return nil, false, rErr
		}
		return bytes.TrimRight(buf.Bytes(), "\r\n"), false, nil
	}
}
