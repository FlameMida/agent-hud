package settings

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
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

	cmd, foreign, unsupported, err := s.readCommandHostCommand(h, raw)
	if err != nil {
		return st, fmt.Errorf("parse %s: %w", sp, err)
	}
	st.Command = cmd
	switch {
	case unsupported:
		// The status line is an array of tables: not the documented `[section] command` shape, so
		// agent-hud never reports it as wired and never edits it. The element's command is still
		// reported truthfully — as the foreign owner when it is a third-party command, or as
		// agent-hud's own (not wired) command otherwise — and the message always names the array so
		// the user learns why wire/unwire refuse to manage the file.
		st.ForeignOwner = foreign
		if foreign {
			st.StatusMessage = fmt.Sprintf("foreign statusLine configured as an array of tables (%s); agent-hud cannot manage it, edit it manually", cmd)
		} else {
			st.StatusMessage = "status_line is an array of tables, which agent-hud cannot manage; edit it manually"
		}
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

// readCommandHostCommand extracts the status-line command, whether it belongs to a third party and
// whether the status line is written in a shape agent-hud cannot manage (unsupported).
//
// unsupported is true only for TOML hosts whose status line is an array of tables ([[status_line]],
// [[ui.status_line]], an array ancestor, or an inline array of tables). In that case cmd carries the
// array element's command (possibly empty) and foreign says whether that command is third-party, so
// callers can report the owner truthfully — but the document must never be edited: there is no
// single `[section] command` key to replace, restore or delete.
func (s *JSONSettingsStore) readCommandHostCommand(h commandHost, raw []byte) (cmd string, foreign bool, unsupported bool, err error) {
	// A blank (missing or empty) settings file is equivalent to an empty document for every format.
	if len(strings.TrimSpace(string(raw))) == 0 {
		return "", false, false, nil
	}
	switch h.kind {
	case kindTOMLSection:
		var shape tomlStatusLineShape
		cmd, shape, err = parseTomlLayoutCommand(raw, commandHostTOMLSection(h.id), "command")
		if err != nil {
			return "", false, false, err
		}
		if shape == tomlShapeArray {
			unsupported = true
		}
	case kindJSONC:
		strict, stdErr := jsonc.StandardizeToJSON(raw)
		if stdErr != nil {
			return "", false, false, stdErr
		}
		doc, pErr := parseSettingsObject(strict)
		if pErr != nil {
			return "", false, false, pErr
		}
		cmd = extractStatusLineCommand(doc["statusLine"])
	case kindJSONNested:
		doc, pErr := parseSettingsObject(raw)
		if pErr != nil {
			return "", false, false, pErr
		}
		cmd = extractStatusLineCommand(nestedStatusLine(doc["ui"]))
	default:
		doc, pErr := parseSettingsObject(raw)
		if pErr != nil {
			return "", false, false, pErr
		}
		cmd = extractStatusLineCommand(doc["statusLine"])
	}
	cmd = strings.TrimSpace(cmd)
	// A document that failed to parse MUST surface an error: treating a corrupt file as
	// "not wired" would let wire/unwire silently rewrite (or skip) a file the host cannot read.
	return cmd, cmd != "" && !isAgentHUDCommand(cmd), unsupported, err
}

// commandHostTOMLSection returns the TOML section path holding the status-line command.
func commandHostTOMLSection(hostID string) []string {
	if hostID == "grok" {
		return []string{"ui", "status_line"}
	}
	return []string{"status_line"}
}

// errUnsupportedStatusLineShape is the refusal every entry point returns for a status line written
// as an array of tables. It is a deliberate, explained refusal (not an "internal error"): there is
// no single `[section] command` key that agent-hud could replace, restore or delete, so the only
// safe action is to leave the user's document untouched and say why. The message names the host and
// the array shape so users (and tests) can recognise it, and never contains "internal error".
func errUnsupportedStatusLineShape(h commandHost, settingsPath, cmd string) error {
	dotted := strings.Join(commandHostTOMLSection(h.id), ".")
	msg := fmt.Sprintf("cannot manage %s status line in %s: [[%s]] is an array of tables, which agent-hud cannot edit safely; convert it to a single [%s] table with command = \"...\" to wire it, or remove it manually to unwire",
		h.id, settingsPath, dotted, dotted)
	if cmd != "" {
		msg += fmt.Sprintf(" (command %q is left untouched)", cmd)
	}
	return errors.New(msg)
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

// tomlStatusLineShape classifies how the status-line section of a TOML document is written.
type tomlStatusLineShape int

const (
	// tomlShapeNone: the section (or the key) does not exist as a table — nothing is configured.
	tomlShapeNone tomlStatusLineShape = iota
	// tomlShapeTable: the documented `[section] key = "..."` (or `section = { key = ... }`) shape.
	tomlShapeTable
	// tomlShapeArray: some segment of the section path is an ARRAY (`[[section]]`, an array
	// ancestor such as `[[ui]]` + `[ui.status_line]`, or `section = [{ ... }]`). BurntSushi decodes
	// those as []map[string]any / []any, not map[string]any. The key then belongs to ONE element of
	// an array, which agent-hud cannot address by path, so it never claims or edits this shape.
	tomlShapeArray
)

// parseTomlLayoutCommand reads section.key from a TOML document and reports in which shape the
// section is written. For tomlShapeArray the returned command is the key's value found inside the
// first array element that carries it (possibly empty) so callers can report the owner, but it is
// NOT the documented status-line setting.
func parseTomlLayoutCommand(raw []byte, section []string, key string) (string, tomlStatusLineShape, error) {
	var doc map[string]any
	if _, err := toml.Decode(string(raw), &doc); err != nil {
		return "", tomlShapeNone, err
	}
	cmd, shape := walkTomlStatusLine(doc, section, key)
	return cmd, shape, nil
}

// walkTomlStatusLine descends a decoded TOML document along path and reads key, reporting the shape
// it found. An array anywhere on the path — the section itself ([[status_line]]), an ancestor
// ([[ui]] + [ui.status_line]), or an inline array of tables (status_line = [{...}]) — makes the
// result tomlShapeArray. Because an array ANCESTOR still has the rest of the path inside each
// element ([[ui]] + [ui.status_line] command=...), the remaining segments are walked inside every
// element and the first element that yields the key wins.
func walkTomlStatusLine(node any, path []string, key string) (string, tomlStatusLineShape) {
	switch t := node.(type) {
	case map[string]any:
		if len(path) == 0 {
			if s, ok := t[key].(string); ok {
				return strings.TrimSpace(s), tomlShapeTable
			}
			// `status_line = [{ command = "..." }]`: the key itself holds an array of inline tables.
			if items, ok := t[key].([]any); ok {
				return firstElementValue(items, nil, key), tomlShapeArray
			}
			return "", tomlShapeNone
		}
		child, present := t[path[0]]
		if !present {
			return "", tomlShapeNone
		}
		return walkTomlStatusLine(child, path[1:], key)
	case []map[string]any: // `[[section]]` and `[[ancestor]]` headers decode to this.
		items := make([]any, len(t))
		for i := range t {
			items[i] = t[i]
		}
		return firstElementValue(items, path, key), tomlShapeArray
	case []any: // an inline array of inline tables.
		return firstElementValue(t, path, key), tomlShapeArray
	}
	return "", tomlShapeNone
}

// firstElementValue returns the result of walking path/key inside the first array element that
// yields the key, so a command in any element is reported rather than hidden behind an earlier
// command-less element.
func firstElementValue(items []any, path []string, key string) string {
	for _, item := range items {
		if cmd, shape := walkTomlStatusLine(item, path, key); shape == tomlShapeTable && cmd != "" {
			return cmd
		}
	}
	return ""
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
	existingCmd, foreign, unsupported, err := s.readCommandHostCommand(h, existing)
	if err != nil {
		return port.WireResult{}, fmt.Errorf("parse %s: %w", sp, err)
	}
	// An array-of-tables status line cannot be edited by path. This is checked BEFORE the foreign
	// guard on purpose: exit 3 / ErrForeignStatusLine promises "re-run with --replace", and for this
	// shape --replace cannot work (appending [status_line] next to [[status_line]] is a TOML
	// redefinition, and editing inside an array element would touch a line agent-hud does not own).
	// So refuse with the accurate explanation instead, and leave the document and the backup
	// directory untouched.
	if unsupported {
		return port.WireResult{}, errUnsupportedStatusLineShape(h, sp, existingCmd)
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
	verifyCmd, verifyForeign, verifyUnsupported, err := s.readCommandHostCommand(h, updated)
	if err != nil {
		return port.WireResult{}, fmt.Errorf("internal error: edited %s failed validation: %w", sp, err)
	}
	if verifyCmd != cmdStr || verifyForeign || verifyUnsupported {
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

// removeEmptyTOMLTable drops the explicit [section] header once it is empty, i.e. no key of the
// table itself is left (a line under [section], an inline-table assignment, or a dotted key that
// stops inside it). Keys that live in a SUBTABLE ([section.child]) are not part of the parent's own
// content: their header is self-sufficient in TOML, so they never keep the parent header alive.
//
// Only the header's own body is deleted, and only when no subtable header follows it. The codex
// editor's deleteSubtable cannot be used here because it removes the whole subtree, which would
// destroy the user's [section.child] tables. A parent header that sits ABOVE its children is
// necessarily hand-written and is left untouched, comments included: agent-hud only ever appends a
// fresh [section] at EOF, which is AFTER every pre-existing subtable (see tomlLayout.setKey), so a
// trailing empty header is the one agent-hud created and it goes away with its last key.
func removeEmptyTOMLTable(doc *tomlLayout, section []string) {
	for _, a := range doc.assignments {
		if tableOwnsAssignment(a, section) {
			return // still in use
		}
	}
	for idx, sec := range doc.sections {
		if sec.isArray || !equalPath(sec.path, section) {
			continue
		}
		// A subtable header after the parent header would be cut adrift by a naive range
		// deletion; leave such hand-written layouts alone.
		if hasSubtableAfter(doc, section, idx) {
			return
		}
		// Swallow the blank line that separated the header from what precedes it, as deleteSubtable
		// does, so no gap is left behind in the middle of a document.
		start := sec.startLine
		if start > 0 && strings.TrimSpace(doc.lines[start-1]) == "" {
			start--
		}
		doc.deleteLineRange(start, doc.sectionBodyEnd(idx))
		return
	}
}

// tableOwnsAssignment reports whether assignment a contributes a value to the table at section
// itself, as opposed to one of its subtables. That is the case when it is written under exactly
// that header, or when it is a dotted key resolving to section plus ONE more segment — a direct
// key of the table written from an ancestor. A dotted key that reaches further down
// (`status_line.extra.foo` at the root) defines a key of the SUBTABLE, not of the parent.
func tableOwnsAssignment(a tomlAssignment, section []string) bool {
	if equalPath(a.section, section) {
		return true
	}
	return len(a.fullPath) == len(section)+1 && hasPathPrefix(a.fullPath, section)
}

// hasSubtableAfter reports whether any explicit header for a strict subtable of section (a table or
// an array of tables) appears after sections[parentIdx] in the document.
func hasSubtableAfter(doc *tomlLayout, section []string, parentIdx int) bool {
	for i := parentIdx + 1; i < len(doc.sections); i++ {
		sec := doc.sections[i]
		if equalPath(sec.path, section) || !hasPathPrefix(sec.path, section) {
			continue
		}
		return true
	}
	return false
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
	// cmd is non-empty only when the current document carries a status-line command that passed the
	// foreign check, i.e. agent-hud's own (a third-party owner returned early just above).
	curCmd, foreign, unsupported, err := s.readCommandHostCommand(h, raw)
	if err != nil {
		return port.UnwireResult{}, fmt.Errorf("parse %s: %w", sp, err)
	}
	// Data-loss guard for an array-of-tables status line, checked BEFORE the foreign guard. The
	// section is not a table, so it used to read as command "" and pass the ownership guard; the
	// editor then matched the `command` key INSIDE the user's array element by path and deleted it.
	// agent-hud never writes this shape, so it refuses here and leaves the document byte-identical
	// — also when the element holds agent-hud's own command (a silent "unwired" would be a false
	// success) and also when it holds a third-party command (ErrForeignStatusLine would promise a
	// --replace that cannot work for this shape). One accurate explanation for every entry point.
	if unsupported {
		return port.UnwireResult{}, errUnsupportedStatusLineShape(h, sp, curCmd)
	}
	if foreign {
		return port.UnwireResult{}, port.ErrForeignStatusLine
	}

	// A --replace backup is only undone while agent-hud's own command is still in the file: that is
	// the one state in which restoring the third-party status line reverts something agent-hud did.
	// Once the file was rewritten, blanked or emptied without our command (cmd == ""), there is
	// nothing of ours to take out and transplanting the old entry would inject a status line into a
	// document agent-hud is no longer part of. unwire is then a no-op: the settings file stays
	// byte-identical and the backup is kept, so that a later wire/unwire cycle can still restore it
	// (and Inspect's backupExists stays truthful).
	if curCmd == "" {
		return port.UnwireResult{Host: h.id, SettingsPath: sp}, nil
	}

	restored := false
	restoredCmd := ""
	var updated []byte
	var skipErr error
	bp := s.backupPath(h.id)
	if previous, prevCmd, ok := s.readCommandHostBackup(h.id); ok {
		if backupCmd, vErr := s.restorableCommandHostBackupCommand(h, previous); vErr != nil {
			skipErr = vErr
		} else {
			// Strip our entry from the CURRENT file first. Unlike every other step of the restore this
			// is about the live settings document, which the plain-removal fallback below edits the
			// same way, so a failure here stays a hard error rather than degrading to "skip backup".
			withoutOurs, sErr := removeCommandHostEntry(h, raw)
			if sErr != nil {
				return port.UnwireResult{}, sErr
			}
			restoredDoc, rErr := s.restoreCommandHostBackup(h, raw, previous, withoutOurs)
			if rErr != nil {
				skipErr = rErr
			} else {
				updated, restored = restoredDoc, true
				restoredCmd = prevCmd
				if restoredCmd == "" {
					restoredCmd = backupCmd
				}
			}
		}
	}
	skipped := ""
	if skipErr != nil {
		// A backup that exists but cannot be used must NEVER block unwire. There is no --force and no
		// other way out, so returning the error here (as this used to do) left the host wired until
		// the backup file was deleted by hand. Fall through to removing agent-hud's entry exactly like
		// a backup that is corrupt JSON or has hadPrevious=false, but say why nothing was restored.
		skipped = fmt.Sprintf("previous statusLine could not be restored from %s: %v", bp, skipErr)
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
		if skipped != "" {
			skipped = setAsideUnusableBackup(bp, skipped)
		}
		return port.UnwireResult{Host: h.id, SettingsPath: sp, SkippedBackupReason: skipped}, nil
	}

	if err := writeAtomicWithPerm(realTarget, updated, perm); err != nil {
		return port.UnwireResult{}, err
	}
	if restored {
		_ = os.Remove(bp)
	}
	if skipped != "" {
		// Only now that agent-hud's entry is really gone is the unusable backup moved out of the way.
		skipped = setAsideUnusableBackup(bp, skipped)
	}
	return port.UnwireResult{
		Host:                h.id,
		SettingsPath:        sp,
		RestoredBackup:      restored,
		RestoredCommand:     restoredCmd,
		SkippedBackupReason: skipped,
	}, nil
}

// restorableCommandHostBackupCommand checks that previous can serve as this host's backup: it must
// parse in the host's format and hold a third-party status-line command. An error is always a defect
// of the backup, never of the current settings file.
func (s *JSONSettingsStore) restorableCommandHostBackupCommand(h commandHost, previous []byte) (string, error) {
	backupCmd, backupForeign, backupUnsupported, err := s.readCommandHostCommand(h, previous)
	if err != nil {
		return "", err
	}
	if backupCmd == "" || !backupForeign || backupUnsupported {
		return "", errors.New("backup does not contain a third-party statusLine")
	}
	return backupCmd, nil
}

// restoreCommandHostBackup returns the document that reinstates the third-party status line stored
// in previous (the byte-exact backed-up document) on top of current, which still holds agent-hud's
// entry; withoutOurs is current minus agent-hud's entry. When the current file differs from the backup
// only in that entry the backup is replayed verbatim so comments and formatting come back untouched;
// otherwise only the status-line entry is transplanted into the current file. Every error describes
// a defect of the backup.
func (s *JSONSettingsStore) restoreCommandHostBackup(h commandHost, current, previous, withoutOurs []byte) ([]byte, error) {
	withoutTheirs, err := removeCommandHostEntry(h, previous)
	if err != nil {
		return nil, err
	}
	same := sameSettingsDocument(withoutOurs, withoutTheirs)
	if same && h.kind == kindTOMLSection {
		// TOML needs a second, value-level check. sameSettingsDocument trims every line, but
		// inside a multi-line string (triple-quoted) leading whitespace and blank lines are
		// part of the VALUE. An edit there therefore looks like "nothing changed" and the
		// stale backup would be replayed over it; the decoded values differ, so the transplant
		// path is taken instead.
		//
		// This refines the textual check rather than replacing it: comment, quoting and
		// key-order edits decode identically, and the textual check keeps them significant.
		valuesSame, tErr := sameTomlValues(withoutOurs, withoutTheirs)
		if tErr != nil {
			return nil, fmt.Errorf("backup is not comparable with the current settings: %w", tErr)
		}
		same = valuesSame
	}
	if same {
		return previous, nil
	}
	transplanted, err := restoreCommandHostEntry(h, current, previous)
	if err != nil {
		return nil, err
	}
	// The transplant must yield a file the host can parse and that carries the old command.
	backupCmd, _, _, _ := s.readCommandHostCommand(h, previous)
	gotCmd, gotForeign, gotUnsupported, err := s.readCommandHostCommand(h, transplanted)
	if err != nil || gotCmd != backupCmd || !gotForeign || gotUnsupported {
		return nil, fmt.Errorf("restored settings would not carry the previous statusLine (got %q, err=%v)", gotCmd, err)
	}
	return transplanted, nil
}

// setAsideUnusableBackup moves an unusable backup out of the backups directory under a ".corrupt"
// suffix so that Inspect stops advertising a backup that cannot be restored and the next
// wire --replace does not treat it as a rollback target. The file is never deleted and an earlier
// set-aside copy is never overwritten (.corrupt, .corrupt.1, ...). It returns reason extended with
// the new location, or reason unchanged when the file could not be moved (best effort: unwire has
// already succeeded at this point and must not fail because of it).
func setAsideUnusableBackup(bp, reason string) string {
	for i := 0; i < 1000; i++ {
		target := bp + ".corrupt"
		if i > 0 {
			target = fmt.Sprintf("%s.corrupt.%d", bp, i)
		}
		if _, err := os.Lstat(target); err == nil {
			continue
		}
		if err := os.Rename(bp, target); err != nil {
			return reason
		}
		return fmt.Sprintf("%s (unusable backup kept as %s)", reason, target)
	}
	return reason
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
//
// For the TOML hosts this alone is NOT sufficient to conclude "nothing else changed": the
// normalisation also discards whitespace inside multi-line strings, where it is significant.
// Callers combine it with sameTomlValues for those hosts.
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

// sameTomlValues reports whether two TOML documents (each already stripped of the status-line
// entry) decode to the same values. Unlike a textual comparison it treats leading whitespace and
// blank lines inside a multi-line string as part of the value, so a user edit there is a change.
func sameTomlValues(a, b []byte) (bool, error) {
	var aDoc, bDoc map[string]any
	if _, err := toml.Decode(string(a), &aDoc); err != nil {
		return false, err
	}
	if _, err := toml.Decode(string(b), &bDoc); err != nil {
		return false, err
	}
	return tomlValuesEqual(aDoc, bDoc), nil
}

// tomlValuesEqual is reflect.DeepEqual for values produced by toml.Decode into map[string]any,
// with the one adjustment that type makes necessary: time.Time is compared with Equal. Decoding
// keeps the written offset, so DeepEqual reports the same instant written as "Z" and as "-07:00"
// as different values.
func tomlValuesEqual(a, b any) bool {
	switch x := a.(type) {
	case time.Time:
		y, ok := b.(time.Time)
		return ok && x.Equal(y)
	case map[string]any:
		y, ok := b.(map[string]any)
		if !ok || len(x) != len(y) {
			return false
		}
		for k, v := range x {
			yv, ok := y[k]
			if !ok || !tomlValuesEqual(v, yv) {
				return false
			}
		}
		return true
	case []any:
		y, ok := b.([]any)
		if !ok || len(x) != len(y) {
			return false
		}
		for i := range x {
			if !tomlValuesEqual(x[i], y[i]) {
				return false
			}
		}
		return true
	case []map[string]any:
		y, ok := b.([]map[string]any)
		if !ok || len(x) != len(y) {
			return false
		}
		for i := range x {
			if !tomlValuesEqual(x[i], y[i]) {
				return false
			}
		}
		return true
	default:
		return reflect.DeepEqual(a, b)
	}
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
