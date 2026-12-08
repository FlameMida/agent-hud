package settings

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"bytes"
	"strconv"

	"github.com/BurntSushi/toml"
	"github.com/tailscale/hujson"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/jsonc"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/paths"
	"github.com/FlameMida/agent-hud/internal/port"
)

// commandHost describes a paradigm-A host whose status line is a single shell command stored in a
// settings file. The five hosts added here (kimi, qwen, cursor, grok, copilot) all spawn
// `agent-hud render --host <id>` as a short-lived process and read JSON from stdin, differing only in
// where the command lives and which file format encodes it.
type commandHost struct {
	id       string
	binaries []string
	// path resolves the settings file (respecting the host's env overrides).
	path func(s *JSONSettingsStore) (string, error)
	// kind selects the on-disk encoding / key layout.
	kind commandHostKind
}

type commandHostKind int

const (
	// kindJSONTopLevel: { "statusLine": { "type": "command", "command": "..." } } — strict JSON, top-level key.
	kindJSONTopLevel commandHostKind = iota
	// kindJSONC: like kindJSONTopLevel but the file may contain comments (hujson, comment-preserving).
	kindJSONC
	// kindJSONNested: { "ui": { "statusLine": { ... , "respectUserColors": true } } } — strict JSON.
	kindJSONNested
	// kindTOMLSection: [section] command = "..." — TOML, comment/format preserving editor.
	kindTOMLSection
)

var commandHosts = map[string]commandHost{
	"kimi": {
		id:       "kimi",
		binaries: []string{"kimi"},
		path: func(s *JSONSettingsStore) (string, error) {
			if dir := strings.TrimSpace(s.envVal("KIMI_CODE_HOME")); dir != "" {
				return filepath.Join(expandTildePath(dir, paths.HomeDir(s.env)), "tui.toml"), nil
			}
			home := paths.HomeDir(s.env)
			if home == "" {
				return "", fmt.Errorf("cannot resolve HOME/USERPROFILE for kimi tui.toml")
			}
			return filepath.Join(home, ".kimi-code", "tui.toml"), nil
		},
		kind: kindTOMLSection,
	},
	"qwen": {
		id:       "qwen",
		binaries: []string{"qwen"},
		path: func(s *JSONSettingsStore) (string, error) {
			if dir := strings.TrimSpace(s.envVal("QWEN_HOME")); dir != "" {
				return filepath.Join(expandTildePath(dir, paths.HomeDir(s.env)), "settings.json"), nil
			}
			home := paths.HomeDir(s.env)
			if home == "" {
				return "", fmt.Errorf("cannot resolve HOME/USERPROFILE for qwen settings.json")
			}
			return filepath.Join(home, ".qwen", "settings.json"), nil
		},
		kind: kindJSONNested,
	},
	"cursor": {
		id:       "cursor",
		binaries: []string{"cursor-agent", "agent-host"},
		path: func(s *JSONSettingsStore) (string, error) {
			dir := strings.TrimSpace(s.envVal("CURSOR_CONFIG_DIR"))
			if dir == "" {
				if xdg := strings.TrimSpace(s.envVal("XDG_CONFIG_HOME")); xdg != "" {
					dir = filepath.Join(expandTildePath(xdg, paths.HomeDir(s.env)), "cursor")
				} else {
					home := paths.HomeDir(s.env)
					if home == "" {
						return "", fmt.Errorf("cannot resolve HOME/USERPROFILE for cursor cli-config.json")
					}
					dir = filepath.Join(home, ".cursor")
				}
			}
			return filepath.Join(expandTildePath(dir, paths.HomeDir(s.env)), "cli-config.json"), nil
		},
		kind: kindJSONTopLevel,
	},
	"grok": {
		id:       "grok",
		binaries: []string{"grok", "agent"},
		path: func(s *JSONSettingsStore) (string, error) {
			if dir := strings.TrimSpace(s.envVal("GROK_HOME")); dir != "" {
				return filepath.Join(expandTildePath(dir, paths.HomeDir(s.env)), "config.toml"), nil
			}
			home := paths.HomeDir(s.env)
			if home == "" {
				return "", fmt.Errorf("cannot resolve HOME/USERPROFILE for grok config.toml")
			}
			return filepath.Join(home, ".grok", "config.toml"), nil
		},
		kind: kindTOMLSection,
	},
	"copilot": {
		id:       "copilot",
		binaries: []string{"copilot"},
		path: func(s *JSONSettingsStore) (string, error) {
			if dir := strings.TrimSpace(s.envVal("COPILOT_HOME")); dir != "" {
				return filepath.Join(expandTildePath(dir, paths.HomeDir(s.env)), "settings.json"), nil
			}
			home := paths.HomeDir(s.env)
			if home == "" {
				return "", fmt.Errorf("cannot resolve HOME/USERPROFILE for copilot settings.json")
			}
			return filepath.Join(home, ".copilot", "settings.json"), nil
		},
		kind: kindJSONC,
	},
}

// CommandHostIDs lists the paradigm-A command hosts registered here, in a stable display order.
func CommandHostIDs() []string { return []string{"kimi", "qwen", "cursor", "grok", "copilot"} }

func isCommandHost(host string) bool {
	_, ok := commandHosts[strings.ToLower(strings.TrimSpace(host))]
	return ok
}

// commandHostBackup stores the byte-exact previous settings document of a command host so that
// unwire can restore it verbatim (including comments, key order and whitespace). Text is stored
// base64-encoded because TOML documents are not valid JSON and must not be re-serialized.
type commandHostBackup struct {
	Host        string `json:"host"`
	BackedUpAt  string `json:"backedUpAt"`
	HadPrevious bool   `json:"hadPrevious"`
	PreviousB64 string `json:"previousB64,omitempty"`
	PreviousCmd string `json:"previousCmd,omitempty"`
}

func (s *JSONSettingsStore) writeCommandHostBackup(host string, previous []byte, prevCmd string) (string, error) {
	bp := s.backupPath(host)
	encoded, err := json.MarshalIndent(commandHostBackup{
		Host:        host,
		BackedUpAt:  time.Now().UTC().Format(time.RFC3339),
		HadPrevious: true,
		PreviousB64: base64.StdEncoding.EncodeToString(previous),
		PreviousCmd: prevCmd,
	}, "", "  ")
	if err != nil {
		return "", err
	}
	encoded = append(encoded, '\n')
	return bp, writeAtomicWithPerm(bp, encoded, 0o600)
}

// readCommandHostBackup returns the previously backed-up document, or nil when none exists.
func (s *JSONSettingsStore) readCommandHostBackup(host string) (previous []byte, prevCmd string, ok bool) {
	raw, err := os.ReadFile(s.backupPath(host))
	if err != nil {
		return nil, "", false
	}
	var b commandHostBackup
	if json.Unmarshal(raw, &b) != nil || !b.HadPrevious || b.PreviousB64 == "" {
		return nil, "", false
	}
	decoded, err := base64.StdEncoding.DecodeString(b.PreviousB64)
	if err != nil {
		return nil, "", false
	}
	return decoded, b.PreviousCmd, true
}

// inspectCommandHost reports wiring state without mutating the host's settings file.
func (s *JSONSettingsStore) inspectCommandHost(h commandHost) (port.HostWireStatus, error) {
	sp, err := h.path(s)
	if err != nil {
		return port.HostWireStatus{}, err
	}
	st := port.HostWireStatus{
		Host:         h.id,
		SettingsPath: sp,
		Detected:     s.detectHost(sp, h.binaries...),
	}
	if _, bErr := os.Stat(s.backupPath(h.id)); bErr != nil {
		// no backup yet
	} else {
		st.BackupExists = true
	}

	raw, err := os.ReadFile(sp)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			st.StatusMessage = "not wired"
			return st, nil
		}
		return st, err
	}

	cmd, foreign, err := s.readCommandHostCommand(h, raw)
	if err != nil {
		return st, fmt.Errorf("parse %s: %w", sp, err)
	}
	st.Command = cmd
	switch {
	case cmd != "" && foreign:
		st.ForeignOwner = true
		st.StatusMessage = fmt.Sprintf("foreign statusLine configured (%s)", cmd)
	case cmd != "":
		st.Wired = true
		st.StatusMessage = "wired"
	default:
		st.StatusMessage = "not wired"
	}
	return st, nil
}

// readCommandHostCommand extracts the status-line command and whether it belongs to a third party.
func (s *JSONSettingsStore) readCommandHostCommand(h commandHost, raw []byte) (cmd string, foreign bool, err error) {
	// A blank (missing or empty) settings file is equivalent to an empty document for every format.
	if len(strings.TrimSpace(string(raw))) == 0 {
		return "", false, nil
	}
	switch h.kind {
	case kindTOMLSection:
		cmd, err = parseTomlLayoutCommand(raw, commandHostTOMLSection(h.id), "command")
		if err != nil {
			return "", false, err
		}
	case kindJSONC:
		strict, stdErr := jsonc.StandardizeToJSON(raw)
		if stdErr != nil {
			return "", false, stdErr
		}
		doc, pErr := parseSettingsObject(strict)
		if pErr != nil {
			return "", false, pErr
		}
		cmd = extractStatusLineCommand(doc["statusLine"])
	case kindJSONNested:
		doc, pErr := parseSettingsObject(raw)
		if pErr != nil {
			return "", false, pErr
		}
		cmd = extractStatusLineCommand(nestedStatusLine(doc["ui"]))
	default:
		doc, pErr := parseSettingsObject(raw)
		if pErr != nil {
			return "", false, pErr
		}
		cmd = extractStatusLineCommand(doc["statusLine"])
	}
	cmd = strings.TrimSpace(cmd)
	// A document that failed to parse MUST surface an error: treating a corrupt file as
	// "not wired" would let wire/unwire silently rewrite (or skip) a file the host cannot read.
	return cmd, cmd != "" && !isAgentHUDCommand(cmd), err
}

// commandHostTOMLSection returns the TOML section path holding the status-line command.
func commandHostTOMLSection(hostID string) []string {
	if hostID == "grok" {
		return []string{"ui", "status_line"}
	}
	return []string{"status_line"}
}

func nestedStatusLine(uiRaw json.RawMessage) []byte {
	if len(uiRaw) == 0 {
		return nil
	}
	var ui map[string]json.RawMessage
	if json.Unmarshal(uiRaw, &ui) != nil || ui == nil {
		return nil
	}
	return ui["statusLine"]
}

// parseTomlLayoutCommand reads section.command from a TOML document via the layout editor's scanner.
func parseTomlLayoutCommand(raw []byte, section []string, key string) (string, error) {
	var doc map[string]any
	if _, err := toml.Decode(string(raw), &doc); err != nil {
		return "", err
	}
	cur := doc
	for _, seg := range section {
		next, ok := cur[seg].(map[string]any)
		if !ok {
			return "", nil
		}
		cur = next
	}
	v, ok := cur[key].(string)
	if !ok {
		return "", nil
	}
	return strings.TrimSpace(v), nil
}

func (s *JSONSettingsStore) wireCommandHost(h commandHost, binaryPath string, opts port.WireOptions) (port.WireResult, error) {
	bin := strings.TrimSpace(binaryPath)
	if bin == "" {
		return port.WireResult{}, fmt.Errorf("binary path cannot be empty")
	}
	sp, err := h.path(s)
	if err != nil {
		return port.WireResult{}, err
	}
	realTarget, perm, err := resolveTargetAndPerm(sp)
	if err != nil {
		return port.WireResult{}, err
	}
	unlock, err := paths.AcquireFileLock(realTarget+".lock", lockStaleAge, 200*time.Millisecond)
	if err != nil {
		return port.WireResult{}, fmt.Errorf("lock %s: %w", realTarget, err)
	}
	defer unlock()

	existing, err := os.ReadFile(realTarget)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return port.WireResult{}, err
	}
	existingCmd, foreign, err := s.readCommandHostCommand(h, existing)
	if err != nil {
		return port.WireResult{}, fmt.Errorf("parse %s: %w", sp, err)
	}
	if foreign && !opts.Replace {
		return port.WireResult{}, port.ErrForeignStatusLine
	}

	cmdStr := formatRenderCommand(bin, h.id)
	updated, err := renderCommandHostDocument(h, existing, cmdStr)
	if err != nil {
		return port.WireResult{}, err
	}
	// Verify the edited document in memory BEFORE any backup or disk mutation.
	verifyCmd, verifyForeign, err := s.readCommandHostCommand(h, updated)
	if err != nil {
		return port.WireResult{}, fmt.Errorf("internal error: edited %s failed validation: %w", sp, err)
	}
	if verifyCmd != cmdStr || verifyForeign {
		return port.WireResult{}, fmt.Errorf("internal error: edited %s did not yield the expected command (%q)", sp, verifyCmd)
	}

	// Only a foreign command needs a backup; re-wiring agent-hud's own command is a plain idempotent update.
	var prevBackup []byte
	hadPrevBackup := false
	backupPath := ""
	if foreign {
		if prev, pErr := os.ReadFile(s.backupPath(h.id)); pErr == nil {
			prevBackup = prev
			hadPrevBackup = true
		}
		if backupPath, err = s.writeCommandHostBackup(h.id, existing, existingCmd); err != nil {
			return port.WireResult{}, fmt.Errorf("backup previous statusLine: %w", err)
		}
	}

	if err := writeAtomicWithPerm(realTarget, []byte(updated), perm); err != nil {
		if backupPath != "" {
			if hadPrevBackup {
				_ = writeAtomicWithPerm(backupPath, prevBackup, 0o600)
			} else {
				_ = os.Remove(backupPath)
			}
		}
		return port.WireResult{}, err
	}

	return port.WireResult{
		Host:         h.id,
		SettingsPath: sp,
		Command:      cmdStr,
		BackupPath:   backupPath,
		Replaced:     foreign,
	}, nil
}

// removeEmptyTOMLTable drops the explicit [section] header (plus its dotted-key assignments, of
// which there are none at this point) when neither the table nor any subtable holds a value anymore.
// User content such as comments directly attached to the header is removed with it, which is the
// same trade-off the codex editor makes when it deletes a table it owns.
func removeEmptyTOMLTable(doc *tomlLayout, section []string) {
	for _, a := range doc.assignments {
		if hasPathPrefix(a.fullPath, section) {
			return // still in use
		}
	}
	for _, sec := range doc.sections {
		if sec.isArray || !hasPathPrefix(sec.path, section) {
			continue
		}
		if equalPath(sec.path, section) {
			continue
		}
		// A subtable exists ([section.child]); it is empty too, but keep the parent header so the
		// child remains reachable — deleting the parent would orphan it.
		return
	}
	doc.deleteSubtable(section)
}

// renderCommandHostDocument returns the edited settings document for host h with cmd as the status-line command.
func renderCommandHostDocument(h commandHost, existing []byte, cmd string) ([]byte, error) {
	switch h.kind {
	case kindTOMLSection:
		section := commandHostTOMLSection(h.id)
		out := applyCommandHostTOMLEdits(string(existing), section, cmd)
		// Verify with a real TOML parser before anything touches disk.
		if _, err := toml.Decode(out, &map[string]any{}); err != nil {
			return nil, fmt.Errorf("internal error: edited TOML for %s is invalid: %w", h.id, err)
		}
		return []byte(out), nil

	case kindJSONNested:
		doc, err := parseSettingsObjectLoose(existing)
		if err != nil {
			return nil, err
		}
		ui := parseNested(doc, "ui")
		ui["statusLine"] = mustJSON(map[string]any{
			"type":              "command",
			"command":           cmd,
			"respectUserColors": true,
		})
		doc["ui"] = mustJSON(ui)
		return marshalSettingsDoc(doc)

	case kindJSONC:
		return jsonc.SetTopLevelObject(existing, "statusLine", map[string]any{
			"type":    "command",
			"command": cmd,
			"padding": 0,
		})

	default: // kindJSONTopLevel
		doc, err := parseSettingsObjectLoose(existing)
		if err != nil {
			return nil, err
		}
		doc["statusLine"] = mustJSON(map[string]any{
			"type":    "command",
			"command": cmd,
			"padding": 0,
		})
		return marshalSettingsDoc(doc)
	}
}

func parseSettingsObjectLoose(raw []byte) (map[string]json.RawMessage, error) {
	if len(strings.TrimSpace(string(raw))) == 0 {
		return map[string]json.RawMessage{}, nil
	}
	return parseSettingsObject(raw)
}

func parseNested(doc map[string]json.RawMessage, key string) map[string]json.RawMessage {
	sl := doc[key]
	if len(sl) == 0 {
		return map[string]json.RawMessage{}
	}
	var nested map[string]json.RawMessage
	if json.Unmarshal(sl, &nested) != nil || nested == nil {
		return map[string]json.RawMessage{}
	}
	return nested
}

func mustJSON(v any) json.RawMessage {
	encoded, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return encoded
}

func marshalSettingsDoc(doc map[string]json.RawMessage) ([]byte, error) {
	out, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(out, '\n'), nil
}

// applyCommandHostTOMLEdits performs the surgical edit for kimi/grok using the codex TOML editor.
func applyCommandHostTOMLEdits(src string, section []string, cmd string) string {
	doc := parseTomlLayout(src)
	if len(section) == 2 && section[0] == "ui" && section[1] == "status_line" {
		doc.setKey(section, "type", tomlQuote("command"))
	}
	doc.setKey(section, "command", tomlQuote(cmd))
	return doc.render()
}

// unwireCommandHost removes agent-hud's status-line command (restoring a backed-up foreign config).
func (s *JSONSettingsStore) unwireCommandHost(h commandHost) (port.UnwireResult, error) {
	sp, err := h.path(s)
	if err != nil {
		return port.UnwireResult{}, err
	}
	realTarget, perm, err := resolveTargetAndPerm(sp)
	if err != nil {
		return port.UnwireResult{}, err
	}
	unlock, err := paths.AcquireFileLock(realTarget+".lock", lockStaleAge, 200*time.Millisecond)
	if err != nil {
		return port.UnwireResult{}, fmt.Errorf("lock %s: %w", realTarget, err)
	}
	defer unlock()

	raw, err := os.ReadFile(realTarget)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return port.UnwireResult{Host: h.id, SettingsPath: sp}, nil
		}
		return port.UnwireResult{}, err
	}

	// Ownership guard MUST run before touching any backup or deleting keys.
	_, foreign, err := s.readCommandHostCommand(h, raw)
	if err != nil {
		return port.UnwireResult{}, fmt.Errorf("parse %s: %w", sp, err)
	}
	if foreign {
		return port.UnwireResult{}, port.ErrForeignStatusLine
	}

	restored := false
	restoredCmd := ""
	var updated []byte
	bp := s.backupPath(h.id)
	if previous, prevCmd, ok := s.readCommandHostBackup(h.id); ok {
		// Refuse to restore a backup that is not valid for this host's format or holds our own command.
		backupCmd, backupForeign, rErr := s.readCommandHostCommand(h, previous)
		if rErr != nil {
			return port.UnwireResult{}, fmt.Errorf("backup %s is not restorable: %w", bp, rErr)
		}
		if backupCmd == "" || !backupForeign {
			return port.UnwireResult{}, fmt.Errorf("backup %s does not contain a third-party statusLine", bp)
		}
		restored = true
		restoredCmd = prevCmd
		if restoredCmd == "" {
			restoredCmd = backupCmd
		}

		// Restore the third-party status line WITHOUT discarding anything the user (or the host)
		// changed in the file since wiring. When the current file differs from the backup only in
		// agent-hud's own entry, the byte-exact backup is replayed so comments and formatting come
		// back untouched; otherwise only the status-line entry is transplanted into the current file.
		withoutOurs, sErr := removeCommandHostEntry(h, raw)
		if sErr != nil {
			return port.UnwireResult{}, sErr
		}
		withoutTheirs, sErr := removeCommandHostEntry(h, previous)
		if sErr != nil {
			return port.UnwireResult{}, fmt.Errorf("backup %s is not restorable: %w", bp, sErr)
		}
		if sameSettingsDocument(withoutOurs, withoutTheirs) {
			updated = previous
		} else {
			transplanted, tErr := restoreCommandHostEntry(h, raw, previous)
			if tErr != nil {
				return port.UnwireResult{}, fmt.Errorf("restore third-party statusLine into the current %s: %w", sp, tErr)
			}
			// The transplant must yield a file the host can parse and that carries the old command.
			gotCmd, gotForeign, vErr := s.readCommandHostCommand(h, transplanted)
			if vErr != nil || gotCmd != backupCmd || !gotForeign {
				return port.UnwireResult{}, fmt.Errorf("internal error: restored %s does not carry the previous statusLine (got %q, err=%v)", sp, gotCmd, vErr)
			}
			updated = transplanted
		}
	}
	if updated == nil {
		var rErr error
		updated, rErr = removeCommandHostEntry(h, raw)
		if rErr != nil {
			return port.UnwireResult{}, rErr
		}
	}
	if updated == nil {
		// Nothing to change (blank file without agent-hud's entry): leave the file untouched.
		return port.UnwireResult{Host: h.id, SettingsPath: sp}, nil
	}

	if err := writeAtomicWithPerm(realTarget, updated, perm); err != nil {
		return port.UnwireResult{}, err
	}
	if restored {
		_ = os.Remove(bp)
	}
	return port.UnwireResult{
		Host:            h.id,
		SettingsPath:    sp,
		RestoredBackup:  restored,
		RestoredCommand: restoredCmd,
	}, nil
}

// removeCommandHostEntry deletes agent-hud's status-line entry, leaving all other content intact.
func removeCommandHostEntry(h commandHost, raw []byte) ([]byte, error) {
	// A blank (0-byte) settings file holds nothing to remove; it stays blank rather than failing.
	if len(strings.TrimSpace(string(raw))) == 0 {
		return nil, nil
	}
	switch h.kind {
	case kindTOMLSection:
		section := commandHostTOMLSection(h.id)
		doc := parseTomlLayout(string(raw))
		// Delete ONLY agent-hud's own keys so sibling settings the user placed in the same
		// table (e.g. kimi's `items = [...]`) survive. The section header itself is dropped
		// afterwards when nothing else lives in it (see removeEmptyTOMLTable).
		own := []string{"command"}
		if h.id == "grok" {
			own = append(own, "type")
		}
		// The table may also be written as an inline-table assignment
		// (`status_line = { command = "..." }`); handle that shape before the explicit keys.
		if changed, _ := doc.deleteInlineTableKeys(section, own); changed {
			out := doc.render()
			if _, err := toml.Decode(out, &map[string]any{}); err != nil {
				return nil, fmt.Errorf("internal error: unwired TOML for %s is invalid: %w", h.id, err)
			}
			return []byte(out), nil
		}
		for _, k := range own {
			doc.deleteKeyExact(append(append([]string(nil), section...), k))
		}
		removeEmptyTOMLTable(doc, section)
		out := doc.render()
		if _, err := toml.Decode(out, &map[string]any{}); err != nil {
			return nil, fmt.Errorf("internal error: unwired TOML for %s is invalid: %w", h.id, err)
		}
		return []byte(out), nil

	case kindJSONNested:
		doc, err := parseSettingsObject(raw)
		if err != nil {
			return nil, err
		}
		ui := parseNested(doc, "ui")
		delete(ui, "statusLine")
		if len(ui) > 0 {
			doc["ui"] = mustJSON(ui)
		} else {
			delete(doc, "ui")
		}
		return marshalSettingsDoc(doc)

	case kindJSONC:
		return jsonc.DeleteTopLevelKey(raw, "statusLine")

	default: // kindJSONTopLevel
		doc, err := parseSettingsObject(raw)
		if err != nil {
			return nil, err
		}
		delete(doc, "statusLine")
		return marshalSettingsDoc(doc)
	}
}

// sameSettingsDocument compares two documents of the same host format ignoring whitespace
// differences that the editors may normalise (indentation, blank lines, trailing newline).
func sameSettingsDocument(a, b []byte) bool {
	norm := func(x []byte) string {
		lines := strings.Split(strings.ReplaceAll(string(x), "\r\n", "\n"), "\n")
		out := make([]string, 0, len(lines))
		for _, l := range lines {
			l = strings.TrimSpace(l)
			if l != "" {
				out = append(out, l)
			}
		}
		return strings.Join(out, "\n")
	}
	return norm(a) == norm(b)
}

// restoreCommandHostEntry transplants the third-party status-line entry from backup into current,
// leaving every other current setting and comment in place. current holds agent-hud's own entry.
func restoreCommandHostEntry(h commandHost, current, backup []byte) ([]byte, error) {
	switch h.kind {
	case kindTOMLSection:
		section := commandHostTOMLSection(h.id)
		// 1. Strip agent-hud's keys from the current document.
		stripped, err := removeCommandHostEntry(h, current)
		if err != nil {
			return nil, err
		}
		// 2. Re-apply the backed-up table's keys (command, and type when present) in their original order.
		var old map[string]any
		if _, dErr := toml.Decode(string(backup), &old); dErr != nil {
			return nil, dErr
		}
		table := old
		for _, seg := range section {
			next, ok := table[seg].(map[string]any)
			if !ok {
				return nil, fmt.Errorf("backup lacks [%s]", strings.Join(section, "."))
			}
			table = next
		}
		out := parseTomlLayout(string(stripped))
		for _, key := range []string{"type", "command"} {
			v, ok := table[key]
			if !ok {
				continue
			}
			expr, qErr := tomlValueExpr(v)
			if qErr != nil {
				return nil, qErr
			}
			out.setKey(section, key, expr)
		}
		rendered := out.render()
		if _, vErr := toml.Decode(rendered, &map[string]any{}); vErr != nil {
			return nil, fmt.Errorf("internal error: restored TOML for %s is invalid: %w", h.id, vErr)
		}
		return []byte(rendered), nil

	case kindJSONNested:
		cur, err := parseSettingsObjectLoose(current)
		if err != nil {
			return nil, err
		}
		old, err := parseSettingsObjectLoose(backup)
		if err != nil {
			return nil, err
		}
		ui := parseNested(cur, "ui")
		ui["statusLine"] = parseNested(old, "ui")["statusLine"]
		cur["ui"] = mustJSON(ui)
		return marshalSettingsDoc(cur)

	case kindJSONC:
		// Carry the backed-up statusLine object (comments and all) into the current JSONC document.
		doc, err := hujson.Parse(bytes.Clone(backup))
		if err != nil {
			return nil, err
		}
		obj, ok := doc.Value.(*hujson.Object)
		if !ok {
			return nil, fmt.Errorf("settings root is not a JSON object")
		}
		var previousValue *hujson.Value
		lead := ""
		for i := range obj.Members {
			if lit, ok := obj.Members[i].Name.Value.(hujson.Literal); ok && lit.String() == "statusLine" {
				previousValue = &obj.Members[i].Value
				lead = string(obj.Members[i].Name.BeforeExtra)
				break
			}
		}
		if previousValue == nil {
			return nil, fmt.Errorf("backup lacks statusLine")
		}
		return jsonc.SetTopLevelValue(current, "statusLine", previousValue.Pack(), lead)

	default: // kindJSONTopLevel
		cur, err := parseSettingsObjectLoose(current)
		if err != nil {
			return nil, err
		}
		old, err := parseSettingsObjectLoose(backup)
		if err != nil {
			return nil, err
		}
		prev, ok := old["statusLine"]
		if !ok {
			return nil, fmt.Errorf("backup lacks statusLine")
		}
		cur["statusLine"] = prev
		return marshalSettingsDoc(cur)
	}
}

// tomlValueExpr renders a decoded TOML scalar as a TOML right-hand-side expression.
func tomlValueExpr(v any) (string, error) {
	switch t := v.(type) {
	case string:
		return tomlQuote(t), nil
	case bool:
		return strconv.FormatBool(t), nil
	case int64:
		return strconv.FormatInt(t, 10), nil
	case float64:
		return strconv.FormatFloat(t, 'g', -1, 64), nil
	default:
		return "", fmt.Errorf("unsupported TOML value type %T", v)
	}
}
