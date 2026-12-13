package settings

import (
	"encoding/json"
	"slices"
	"strings"
)

// OwnershipState classifies whether a host configuration entry belongs to agent-hud,
// to a third-party owner, to an unrecognized non-empty structure, or is absent.
type OwnershipState string

const (
	OwnershipNone    OwnershipState = "none"
	OwnershipOwned   OwnershipState = "owned"
	OwnershipForeign OwnershipState = "foreign"
	OwnershipUnknown OwnershipState = "unknown"
)

// IsBlockingConflict reports whether ownership blocks overwriting without --replace.
// Both Foreign and UnknownNonEmpty map to ForeignOwner=true so wizards and repairs never overwrite them.
func (o OwnershipState) IsBlockingConflict() bool {
	return o == OwnershipForeign || o == OwnershipUnknown
}

// ClassifyHostOwnership classifies a JSON statusLine field (Claude or Agy) into strict three-state ownership.
func ClassifyHostOwnership(host string, raw json.RawMessage) OwnershipState {
	own, _ := ClassifyStatusLineOwnership(host, raw)
	return own
}

// ClassifyStatusLineOwnership parses a host's statusLine JSON value and classifies ownership strictly
// by checking the canonical binary basename (agent-hud / agent-hud.exe) and exact render --host <host> arguments.
func ClassifyStatusLineOwnership(host string, raw json.RawMessage) (OwnershipState, string) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return OwnershipNone, ""
	}

	var strCmd string
	if json.Unmarshal(raw, &strCmd) == nil {
		cmd := strings.TrimSpace(strCmd)
		if cmd == "" {
			return OwnershipNone, ""
		}
		if IsOwnedRenderCommand(host, cmd) {
			return OwnershipOwned, cmd
		}
		return OwnershipForeign, cmd
	}

	var obj map[string]json.RawMessage
	if json.Unmarshal(raw, &obj) == nil {
		if len(obj) == 0 {
			return OwnershipNone, ""
		}
		if rawCmd, hasCmd := obj["command"]; hasCmd {
			var cmdStr string
			if json.Unmarshal(rawCmd, &cmdStr) == nil && strings.TrimSpace(cmdStr) != "" {
				cmd := strings.TrimSpace(cmdStr)
				if IsOwnedRenderCommand(host, cmd) {
					return OwnershipOwned, cmd
				}
				return OwnershipForeign, cmd
			}
		}
		// Non-empty object without a valid string command -> UnknownNonEmpty (blocks overwrite).
		return OwnershipUnknown, ""
	}

	// Non-null, non-string, non-object JSON value -> UnknownNonEmpty.
	return OwnershipUnknown, ""
}

// ClassifyCodexMCPOwnership verifies that [mcp_servers.agent-hud] is a local stdio agent-hud mcp command
// (never a remote HTTP/SSE url table or third-party command).
func ClassifyCodexMCPOwnership(hasMCP bool, cmd string, args []string, hasURL bool) OwnershipState {
	if !hasMCP {
		return OwnershipNone
	}
	if hasURL {
		return OwnershipForeign
	}
	if strings.TrimSpace(cmd) == "" {
		return OwnershipUnknown
	}
	if isAgentHUDBinaryToken(cmd) && slices.Equal(args, []string{"mcp"}) {
		return OwnershipOwned
	}
	return OwnershipForeign
}

// IsOwnedRenderCommand checks whether cmd invokes the agent-hud binary directly with `render --host <host>`.
func IsOwnedRenderCommand(host, cmd string) bool {
	toks := splitCommandTokens(cmd)
	if len(toks) < 3 {
		return false
	}
	if !isAgentHUDBinaryToken(toks[0]) || toks[1] != "render" {
		return false
	}
	wantHost := strings.ToLower(strings.TrimSpace(host))
	gotHost, ok := extractFlagValue(toks[2:], "--host")
	if !ok {
		return false
	}
	return wantHost == "" || strings.EqualFold(gotHost, wantHost)
}

// IsOwnedHookCommand checks whether cmd invokes the agent-hud binary directly with `hook --host <host> --event <ev>`.
func IsOwnedHookCommand(host, event, cmd string) bool {
	toks := splitCommandTokens(cmd)
	if len(toks) < 4 {
		return false
	}
	if !isAgentHUDBinaryToken(toks[0]) || toks[1] != "hook" {
		return false
	}
	wantHost := strings.ToLower(strings.TrimSpace(host))
	gotHost, hasHost := extractFlagValue(toks[2:], "--host")
	if !hasHost || (wantHost != "" && !strings.EqualFold(gotHost, wantHost)) {
		return false
	}
	gotEvent, hasEvent := extractFlagValue(toks[2:], "--event")
	if !hasEvent || gotEvent == "" {
		return false
	}
	if event != "" && !strings.EqualFold(gotEvent, event) {
		return false
	}
	return true
}

func isAgentHUDBinaryToken(tok string) bool {
	base := strings.ToLower(crossPlatformBaseName(strings.TrimSpace(tok)))
	return base == "agent-hud" || base == "agent-hud.exe"
}

func crossPlatformBaseName(p string) string {
	p = strings.TrimRight(p, `/\`)
	if p == "" {
		return ""
	}
	lastSlash := strings.LastIndexAny(p, `/\`)
	if lastSlash >= 0 {
		return p[lastSlash+1:]
	}
	return p
}

func extractFlagValue(args []string, flagName string) (string, bool) {
	prefix := flagName + "="
	for i := 0; i < len(args); i++ {
		if args[i] == flagName && i+1 < len(args) {
			return strings.TrimSpace(args[i+1]), true
		}
		if strings.HasPrefix(args[i], prefix) {
			return strings.TrimSpace(strings.TrimPrefix(args[i], prefix)), true
		}
	}
	return "", false
}

// splitCommandTokens tokenizes a shell/Windows command string supporting single quotes,
// double quotes, and POSIX '\'' escaping without breaking Windows backslash paths.
func splitCommandTokens(cmd string) []string {
	var tokens []string
	var cur strings.Builder
	inSingle := false
	inDouble := false
	hasToken := false

	for i := 0; i < len(cmd); i++ {
		ch := cmd[i]
		if inSingle {
			if ch == '\'' {
				inSingle = false
			} else {
				cur.WriteByte(ch)
			}
			continue
		}
		if inDouble {
			if ch == '"' {
				inDouble = false
			} else if ch == '\\' && i+1 < len(cmd) && (cmd[i+1] == '"' || cmd[i+1] == '\\') {
				i++
				cur.WriteByte(cmd[i])
			} else {
				cur.WriteByte(ch)
			}
			continue
		}
		switch ch {
		case ' ', '\t', '\r', '\n':
			if hasToken {
				tokens = append(tokens, cur.String())
				cur.Reset()
				hasToken = false
			}
		case '\'':
			inSingle = true
			hasToken = true
		case '"':
			inDouble = true
			hasToken = true
		case '\\':
			// Preserve backslashes in Windows paths (e.g. C:\Users\bin\agent-hud.exe)
			// unless escaping a quote or whitespace.
			if i+1 < len(cmd) && (cmd[i+1] == '\'' || cmd[i+1] == '"' || cmd[i+1] == ' ') {
				i++
				cur.WriteByte(cmd[i])
				hasToken = true
			} else {
				cur.WriteByte(ch)
				hasToken = true
			}
		default:
			cur.WriteByte(ch)
			hasToken = true
		}
	}
	if hasToken {
		tokens = append(tokens, cur.String())
	}
	return tokens
}
