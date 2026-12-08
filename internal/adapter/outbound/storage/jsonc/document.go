package jsonc

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/tailscale/hujson"
)

// SetTopLevelObject sets obj[key] = value in a JSONC document, preserving every comment and the
// layout of unrelated members. An empty document is treated as `{}`. It is used by the host
// settings wiring for hosts whose settings file may contain comments (e.g. Copilot CLI).
// The input buffer is never mutated (hujson aliases the bytes it parses).
func SetTopLevelObject(raw []byte, key string, value any) ([]byte, error) {
	src := bytes.Clone(raw)
	if len(strings.TrimSpace(string(src))) == 0 {
		src = []byte("{}")
	}
	doc, err := hujson.Parse(src)
	if err != nil {
		return nil, err
	}
	if _, ok := doc.Value.(*hujson.Object); !ok {
		return nil, fmt.Errorf("settings root is not a JSON object")
	}
	if err := setPointerLossless(&doc, "/"+key, value); err != nil {
		return nil, err
	}
	out := doc.String()
	if !strings.HasSuffix(out, "\n") {
		out += "\n"
	}
	return []byte(out), nil
}

// SetTopLevelValue sets obj[key] = rawValue where rawValue is an already-encoded JSON(HuJSON)
// value (as produced by hujson.Value.Pack), so comments carried inside it are preserved. It is
// the transplant counterpart of SetTopLevelObject. leadComment, when non-empty, is placed on its
// own line(s) right before the member (hujson keeps a member's leading comments on its name, not
// on the packed value, so a caller transplanting a backed-up member passes them separately).
// The input buffer is never mutated.
func SetTopLevelValue(raw []byte, key string, rawValue []byte, leadComment string) ([]byte, error) {
	src := bytes.Clone(raw)
	if len(strings.TrimSpace(string(src))) == 0 {
		src = []byte("{}")
	}
	doc, err := hujson.Parse(src)
	if err != nil {
		return nil, err
	}
	obj, ok := doc.Value.(*hujson.Object)
	if !ok {
		return nil, fmt.Errorf("settings root is not a JSON object")
	}
	parsed, err := hujson.Parse(bytes.Clone(rawValue))
	if err != nil {
		return nil, fmt.Errorf("value for %q: %w", key, err)
	}
	quotedKey, err := json.Marshal(key)
	if err != nil {
		return nil, err
	}
	lead := leadComment
	if strings.TrimSpace(lead) != "" {
		lead = strings.ReplaceAll(lead, "\r\n", "\n")
		lead = strings.TrimRight(lead, " \t\n")
		if !strings.HasSuffix(lead, "\n") {
			lead += "\n"
		}
	}
	for i := range obj.Members {
		if lit, ok := obj.Members[i].Name.Value.(hujson.Literal); ok && lit.String() == key {
			// Swap only the value; the member keeps its own trailing comments. When the transplant
			// carries a leading comment, it replaces the current leading comment block (which
			// described agent-hud's own entry) so the two are never merged into a misleading mix.
			if lead != "" {
				obj.Members[i].Name.BeforeExtra = hujson.Extra("\n  " + lead + "  ")
			}
			obj.Members[i].Value.Value = parsed.Value
			out := doc.String()
			if !strings.HasSuffix(out, "\n") {
				out += "\n"
			}
			return []byte(out), nil
		}
	}
	nameLead := hujson.Extra("\n  ")
	if lead != "" {
		nameLead = hujson.Extra("\n  " + lead + "  ")
	}
	obj.Members = append(obj.Members, hujson.ObjectMember{
		Name:  hujson.Value{BeforeExtra: nameLead, Value: hujson.Literal(quotedKey)},
		Value: hujson.Value{BeforeExtra: hujson.Extra(" "), Value: parsed.Value},
	})
	if len(obj.Members) == 1 || !strings.Contains(string(obj.AfterExtra), "\n") {
		obj.AfterExtra = hujson.Extra("\n")
	}
	out := doc.String()
	if !strings.HasSuffix(out, "\n") {
		out += "\n"
	}
	return []byte(out), nil
}

// DeleteTopLevelKey removes obj[key] from a JSONC document, preserving comments on other members.
// Comment ownership follows hujson's JSON-Patch "remove" semantics: comments that introduced the
// removed member go with it (they describe a setting that no longer exists), while an end-of-line
// comment on the same line as the removed member is handed to the following member.
// Removing a member is a no-op when the key is absent. The input buffer is never mutated.
func DeleteTopLevelKey(raw []byte, key string) ([]byte, error) {
	doc, err := hujson.Parse(bytes.Clone(raw))
	if err != nil {
		return nil, err
	}
	obj, ok := doc.Value.(*hujson.Object)
	if !ok {
		return nil, fmt.Errorf("settings root is not a JSON object")
	}
	for i := range obj.Members {
		if lit, ok := obj.Members[i].Name.Value.(hujson.Literal); ok && lit.String() == key {
			patch, mErr := json.Marshal([]map[string]string{{"op": "remove", "path": "/" + escapeJSONPointerToken(key)}})
			if mErr != nil {
				return nil, mErr
			}
			if pErr := doc.Patch(patch); pErr != nil {
				return nil, pErr
			}
			break
		}
	}
	out := doc.String()
	if !strings.HasSuffix(out, "\n") {
		out += "\n"
	}
	return []byte(out), nil
}

// escapeJSONPointerToken encodes key per RFC 6901 (~ then /).
func escapeJSONPointerToken(token string) string {
	token = strings.ReplaceAll(token, "~", "~0")
	return strings.ReplaceAll(token, "/", "~1")
}

// StandardizeToJSON converts a JSONC document to strict JSON (comments stripped) for parsing.
// The input buffer is never mutated: hujson aliases the bytes it parses and Standardize rewrites
// comments in place, so the caller's document (which it may still need verbatim) is copied first.
func StandardizeToJSON(raw []byte) ([]byte, error) {
	v, err := hujson.Parse(bytes.Clone(raw))
	if err != nil {
		return nil, err
	}
	v.Standardize()
	return v.Pack(), nil
}
