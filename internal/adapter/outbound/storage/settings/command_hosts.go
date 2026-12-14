package settings

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math"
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
	id string
	// binaries lists the program names that mark the host as detected when one is found on PATH.
	// Only names that are unambiguously this host's own belong here: a generic word such as "agent"
	// or "agent-host" is equally likely to be another product's launcher or alias, and a false
	// Detected makes the setup wizard pre-select the host and write it a settings file. An install
	// that ships under a different name is still detected once it has run, because detectHost also
	// accepts the settings file itself or its parent directory.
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
		binaries: []string{"cursor-agent"},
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
		binaries: []string{"grok"},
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

// commandHostBackup stores the byte-exact previous settings document of a command host so that
// unwire can restore it verbatim (including comments, key order and whitespace). Text is stored
// base64-encoded because TOML documents are not valid JSON and must not be re-serialized.
type commandHostBackup struct {
	Host        string `json:"host"`
	BackedUpAt  string `json:"backedUpAt"`
	HadPrevious bool   `json:"hadPrevious"`
	PreviousB64 string `json:"previousB64,omitempty"`
	PreviousCmd string `json:"previousCmd,omitempty"`
	// SettingsPath is the settings file the previous document was taken from, spelled as
	// backupTargetKey spells it (a short hash, not a path). Records written before this field
	// existed carry nothing; such a record is ambiguous, because the host may read one of several
	// settings directories, and is restored only through the witnesses of an untouched file (see
	// readCommandHostBackup).
	SettingsPath string `json:"settingsPath,omitempty"`
	// WiredB64 is the document wire wrote over PreviousB64: the settings file exactly as the wire
	// left it. Unwire replays the backup while the file still equals this document, so the decision
	// rests on what the wire that did the write recorded rather than on re-rendering the backup
	// with whichever renderer runs at unwire time. Re-rendering alone ties the replay to that
	// renderer: once a later version edits the file differently on wire, every file wired by an
	// earlier version and untouched since is judged "changed" and only transplanted into, and
	// whatever the earlier wire had dropped from agent-hud's own lines is lost for good. Backups
	// written before this field existed carry nothing and are judged by re-rendering (see
	// restoreCommandHostBackup).
	WiredB64 string `json:"wiredB64,omitempty"`
}

// writeCommandHostBackup stores previous, the byte-exact document wire replaces, together with
// wired, the document wire writes in its place. target is the settings file both belong to; the
// backup is kept in a file named after host AND target, so that two config directories of one host
// never overwrite each other's backup (see backupPath).
func (s *JSONSettingsStore) writeCommandHostBackup(host string, target string, previous []byte, prevCmd string, wired []byte) (string, error) {
	bp := s.backupPath(host, target)
	encoded, err := json.MarshalIndent(commandHostBackup{
		Host:         host,
		BackedUpAt:   time.Now().UTC().Format(time.RFC3339),
		HadPrevious:  true,
		PreviousB64:  base64.StdEncoding.EncodeToString(previous),
		PreviousCmd:  prevCmd,
		SettingsPath: backupTargetKey(target),
		WiredB64:     base64.StdEncoding.EncodeToString(wired),
	}, "", "  ")
	if err != nil {
		return "", err
	}
	encoded = append(encoded, '\n')
	return bp, writeAtomicWithPerm(bp, encoded, 0o600)
}

// readCommandHostBackup returns the previously backed-up document of the settings file target and,
// when the backup records it, the document wire wrote over it (nil for a backup that predates that
// record). ok is false and err nil when there is no backup. A backup that exists but cannot be used
// is an error that says why, instead of being mistaken for "no backup": unwire then removes
// agent-hud's entry all the same, but tells the user that nothing was restored and sets the file
// aside, rather than falling silent over a stale document that will never come back. A WiredB64
// that does not decode is treated as absent: the record only widens the cases in which the backup
// is replayed, so a defect in it must not make the backup unusable.
//
// The record is read by (host, target). A record that names ANOTHER target is not ours — the host
// may read several settings directories, each with its own backup — so it is "no backup" here and
// is never touched. When no target-keyed record exists, the legacy per-host file of earlier builds
// is read instead; since it cannot say which settings file it belongs to, it is returned as a
// legacy record (legacy=true) and the caller restores it only on the witnesses of an untouched
// file, never by transplanting into a changed document. The path returned is that of the record
// read, so that the caller removes the file it actually used.
func (s *JSONSettingsStore) readCommandHostBackup(host, target string) (previous []byte, prevCmd string, wired []byte, ok bool, legacy bool, bp string, err error) {
	bp = s.backupPath(host, target)
	raw, rErr := os.ReadFile(bp)
	if rErr != nil {
		if !errors.Is(rErr, os.ErrNotExist) {
			return nil, "", nil, false, false, bp, fmt.Errorf("the backup file cannot be read (%w)", rErr)
		}
		// No record for this target: fall back to the legacy per-host file, if there is one.
		bp = s.legacyBackupPath(host)
		raw, rErr = os.ReadFile(bp)
		if rErr != nil {
			if errors.Is(rErr, os.ErrNotExist) {
				return nil, "", nil, false, false, "", nil
			}
			return nil, "", nil, false, false, bp, fmt.Errorf("the backup file cannot be read (%w)", rErr)
		}
		legacy = true
	}
	var b commandHostBackup
	if uErr := json.Unmarshal(raw, &b); uErr != nil {
		return nil, "", nil, false, false, bp, fmt.Errorf("the backup file is not a valid backup record (%v)", uErr)
	}
	if !b.HadPrevious || b.PreviousB64 == "" {
		return nil, "", nil, false, false, bp, errors.New("the backup record holds no previous statusLine document")
	}
	// A record that names a target must name THIS one. (The keyed file is only ever written with
	// its own key, so this guards a file copied under another name; a legacy record that happens to
	// carry a key is held to the same rule.)
	if b.SettingsPath != "" && b.SettingsPath != backupTargetKey(target) {
		return nil, "", nil, false, false, "", nil
	}
	decoded, dErr := base64.StdEncoding.DecodeString(b.PreviousB64)
	if dErr != nil {
		return nil, "", nil, false, false, bp, fmt.Errorf("the previous statusLine document is not valid base64 (%v)", dErr)
	}
	recorded, wErr := base64.StdEncoding.DecodeString(b.WiredB64)
	if wErr != nil {
		recorded = nil
	}
	return decoded, b.PreviousCmd, recorded, true, legacy, bp, nil
}

// commandHostBackupExists reports whether a backup of the settings file target exists for host.
// Only a record for THIS target counts: the legacy per-host file may belong to another config
// directory of the same host, so it is not reported.
func (s *JSONSettingsStore) commandHostBackupExists(host, target string) bool {
	_, err := os.Stat(s.backupPath(host, target))
	return err == nil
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
	// Only a backup of THIS settings file counts: the legacy per-host file may belong to another
	// config directory of the same host, so it is not reported.
	st.BackupExists = s.commandHostBackupExists(h.id, sp)

	raw, err := os.ReadFile(sp)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			st.StatusMessage = "not wired"
			return st, nil
		}
		return st, err
	}

	cmd, foreign, shape, existing, err := s.readCommandHostCommand(h, raw)
	if err != nil {
		return st, fmt.Errorf("parse %s: %w", sp, err)
	}
	st.Command = cmd
	switch {
	case shape.ambiguous():
		// Two status-line slots hold a status line (Qwen's two generations) and they do not all
		// carry agent-hud's command: which one the host reads cannot be told from the file, so
		// neither "wired" nor "not wired" would be true.
		st.StatusMessage = errAmbiguousQwenStatusLine(sp, raw).Error()
	case shape.unmanageable():
		// The status line is written in a shape agent-hud cannot edit: an array of tables, or an
		// inline table its line editor cannot reach. Neither is the documented `[section] command`
		// shape, so agent-hud never reports it as wired and never edits it. The command is still
		// reported truthfully — as the foreign owner when it is a third-party command, or as
		// agent-hud's own (not wired) command otherwise — and the message names the shape so the
		// user learns why wire/unwire refuse to manage the file.
		st.ForeignOwner = foreign
		what := "as an array of tables"
		if shape == tomlShapeInline {
			what = "as an inline table agent-hud cannot edit"
		}
		if foreign {
			st.StatusMessage = fmt.Sprintf("foreign statusLine configured %s (%s); agent-hud cannot manage it, edit it manually", what, cmd)
		} else {
			st.StatusMessage = fmt.Sprintf("status_line is written %s; agent-hud cannot manage it, edit it manually", what)
		}
	case cmd != "" && foreign:
		st.ForeignOwner = true
		st.StatusMessage = fmt.Sprintf("foreign statusLine configured (%s)", cmd)
	case cmd != "":
		st.Wired = true
		st.StatusMessage = "wired"
	case existing:
		// A status line configured without a command (a preset object, an explicit null, a
		// `type = "disabled"`, a table holding only the user's own keys) is a choice somebody else
		// made. It is reported like a third-party status line — ForeignOwner, which keeps the
		// wizard from pre-selecting the host and makes it ask before replacing — with a message
		// that says what is there.
		st.ForeignOwner = true
		st.StatusMessage = fmt.Sprintf("existing statusLine configured (%s)", describeStatusLineValue(h, raw))
	default:
		st.StatusMessage = "not wired"
	}
	return st, nil
}

// describeStatusLineValue names, for a status message, the status line a document holds without a
// command: "null" for the literal, "preset" for an object of another type, "type = \"disabled\"" for
// a TOML table, or "no command" when it is none of these.
func describeStatusLineValue(h commandHost, raw []byte) string {
	value := commandHostStatusLineValue(h, raw)
	if len(value) == 0 {
		// A TOML table: name the type it declares, if any.
		if h.kind == kindTOMLSection {
			var doc map[string]any
			if _, err := toml.Decode(string(raw), &doc); err == nil {
				if table, ok := tomlTableAt(doc, commandHostTOMLSection(h.id)); ok {
					if t, ok := table["type"].(string); ok && strings.TrimSpace(t) != "" {
						return fmt.Sprintf("type = %q", strings.TrimSpace(t))
					}
				}
			}
		}
		return "no command"
	}
	if strings.EqualFold(strings.TrimSpace(string(value)), "null") {
		return "null"
	}
	var s string
	if json.Unmarshal(value, &s) == nil {
		return fmt.Sprintf("%q", s)
	}
	var obj map[string]json.RawMessage
	if json.Unmarshal(value, &obj) == nil && obj != nil {
		if t := extractStatusLineString(obj["type"]); t != "" {
			return fmt.Sprintf("type %q", t)
		}
		return "an object"
	}
	return strings.TrimSpace(string(value))
}

func extractStatusLineString(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) != nil {
		return ""
	}
	return strings.TrimSpace(s)
}

// readCommandHostCommand extracts the status-line command, whether it belongs to a third party and
// the shape the status line is written in. The shape is tomlShapeTable for every JSON host and for
// a TOML status line in the documented shape; tomlShapeNone when nothing is configured; and
// tomlShapeArray or tomlShapeInline for a TOML status line agent-hud cannot manage.
//
// An unmanageable shape means the document must never be edited: there is no single
// `[section] command` key to replace, restore or delete. In the array case cmd carries the array
// element's command (possibly empty); in the inline case the command itself. foreign says whether
// that command is third-party, so callers can report the owner truthfully.
//
// existing says that the status-line key, table or slot is present and does not carry agent-hud's
// own command: a third-party command, a user preset, an explicit null, a `type = "disabled"`, or a
// TOML table holding only sibling keys. It is scoped to the status line itself, never to a parent
// (`ui = { theme = "dark" }` without a status_line is not an existing status line). What used to
// be read as "not wired" and overwritten without --replace is thereby told apart from "absent".
func (s *JSONSettingsStore) readCommandHostCommand(h commandHost, raw []byte) (cmd string, foreign bool, shape tomlStatusLineShape, existing bool, err error) {
	// A blank (missing or empty) settings file is equivalent to an empty document for every format.
	if len(strings.TrimSpace(string(raw))) == 0 {
		return "", false, tomlShapeNone, false, nil
	}
	switch h.kind {
	case kindTOMLSection:
		cmd, shape, existing, err = readTOMLStatusLine(raw, commandHostTOMLSection(h.id))
		if err != nil {
			return "", false, tomlShapeNone, false, err
		}
	case kindJSONC:
		strict, stdErr := jsonc.StandardizeToJSON(raw)
		if stdErr != nil {
			return "", false, tomlShapeNone, false, stdErr
		}
		doc, pErr := parseSettingsObject(strict)
		if pErr != nil {
			return "", false, tomlShapeNone, false, pErr
		}
		cmd = extractStatusLineCommand(doc["statusLine"])
		existing = len(doc["statusLine"]) > 0
		shape = tomlShapeTable
	case kindJSONNested:
		doc, pErr := parseSettingsObject(raw)
		if pErr != nil {
			return "", false, tomlShapeNone, false, pErr
		}
		slot, top, nested := qwenStatusLineSlots(doc)
		cmd = extractStatusLineCommand(slot.value)
		existing = slot.present
		shape = tomlShapeTable
		if top.present && nested.present {
			// Both of Qwen's slots hold a status line. When every copy carries agent-hud's own
			// command unwire cleans them all (the state an earlier build left behind); otherwise
			// the generation the host runs cannot be told from the file, and the document is
			// refused rather than guessed at.
			topCmd, nestedCmd := extractStatusLineCommand(top.value), extractStatusLineCommand(nested.value)
			if !(isAgentHUDCommand(topCmd) && isAgentHUDCommand(nestedCmd)) {
				shape = tomlShapeAmbiguous
			}
		}
	default:
		doc, pErr := parseSettingsObject(raw)
		if pErr != nil {
			return "", false, tomlShapeNone, false, pErr
		}
		cmd = extractStatusLineCommand(doc["statusLine"])
		existing = len(doc["statusLine"]) > 0
		shape = tomlShapeTable
	}
	cmd = strings.TrimSpace(cmd)
	foreign = cmd != "" && !isAgentHUDCommand(cmd)
	// A document that failed to parse MUST surface an error: treating a corrupt file as
	// "not wired" would let wire/unwire silently rewrite (or skip) a file the host cannot read.
	return cmd, foreign, shape, existing && !isAgentHUDCommand(cmd), err
}

// readTOMLStatusLine reads the status-line command of a TOML document and reports the shape of its
// table and whether the table is present at all. Present means the table itself holds at least one
// key — agent-hud's, a third-party command, or only the user's own (`items`, `type = "disabled"`,
// `refresh_ms`) — in whatever way it is written: under its header, as a dotted key, or as an inline
// table. A table that exists only through a SUBTABLE header (`[status_line.extra]`), or not at all,
// holds nothing of the status line and is not an existing choice: wire finds it and writes to it.
func readTOMLStatusLine(raw []byte, section []string) (cmd string, shape tomlStatusLineShape, present bool, err error) {
	cmd, shape, err = parseTomlLayoutCommand(raw, section, "command")
	if err != nil {
		return "", tomlShapeNone, false, err
	}
	if shape.unmanageable() {
		return cmd, shape, true, nil
	}
	var doc map[string]any
	if _, dErr := toml.Decode(string(raw), &doc); dErr != nil {
		return "", tomlShapeNone, false, dErr
	}
	table, ok := tomlTableAt(doc, section)
	if !ok {
		return cmd, shape, false, nil
	}
	// A key of the table itself, whatever its value — a scalar, a string, an array of scalars
	// (`items = [...]`). Only a SUBTABLE is not a key of the table's own content. (An array of
	// tables as the section's value is the unmanageable shape, returned above.)
	for _, v := range table {
		if _, isTable := v.(map[string]any); !isTable {
			return cmd, shape, true, nil
		}
	}
	return cmd, shape, false, nil
}

// qwenSlot is one of the two places a Qwen Code settings.json can keep its status line.
type qwenSlot struct {
	value   json.RawMessage // nil when absent
	present bool            // the key is written, even as null
}

// qwenStatusLineSlots returns both status-line slots of a decoded Qwen document and the one
// agent-hud manages: the top-level `statusLine`, which the next-generation CLI
// (@qwen-code/cli 1.0) reads, when it is present; otherwise `ui.statusLine`, which the classic CLI
// (0.x) reads and the place a fresh document is written to. A top-level null counts as present: it
// is an explicit "off" there, not an absent setting. The two generations share the file, so this is
// the ONE place the choice is made; every reader and editor goes through it.
func qwenStatusLineSlots(doc map[string]json.RawMessage) (managed qwenSlot, top qwenSlot, nested qwenSlot) {
	top = qwenSlot{value: doc["statusLine"], present: len(doc["statusLine"]) > 0}
	nested = qwenSlot{value: nestedStatusLine(doc["ui"]), present: len(nestedStatusLine(doc["ui"])) > 0}
	if top.present {
		return top, top, nested
	}
	return nested, top, nested
}

// commandHostStatusLineValue returns the status-line value of a document of host h as it is
// written (the raw JSON value, or nil for a TOML host or when nothing is configured).
func commandHostStatusLineValue(h commandHost, raw []byte) json.RawMessage {
	if len(strings.TrimSpace(string(raw))) == 0 {
		return nil
	}
	switch h.kind {
	case kindJSONNested:
		doc, err := parseSettingsObject(raw)
		if err != nil {
			return nil
		}
		slot, _, _ := qwenStatusLineSlots(doc)
		return slot.value
	case kindJSONC:
		strict, err := jsonc.StandardizeToJSON(raw)
		if err != nil {
			return nil
		}
		doc, err := parseSettingsObject(strict)
		if err != nil {
			return nil
		}
		return doc["statusLine"]
	case kindJSONTopLevel:
		doc, err := parseSettingsObject(raw)
		if err != nil {
			return nil
		}
		return doc["statusLine"]
	}
	return nil
}

// commandHostTOMLSection returns the TOML section path holding the status-line command.
func commandHostTOMLSection(hostID string) []string {
	if hostID == "grok" {
		return []string{"ui", "status_line"}
	}
	return []string{"status_line"}
}

// commandHostOwnKeys lists the keys of the status-line table that belong to agent-hud, the only
// ones it replaces, restores or deletes: the command, and the type for the host whose status line
// needs one (grok). Sibling settings a user put in the same table (kimi's items) are not among them.
func commandHostOwnKeys(hostID string) []string {
	if hostID == "grok" {
		return []string{"command", "type"}
	}
	return []string{"command"}
}

// errUnmanageableStatusLine is the refusal every entry point returns for a status line written in a
// shape agent-hud cannot edit: an array of tables, or an inline table the line editor cannot reach.
// It is a deliberate, explained refusal (not an "internal error"): there is no single
// `[section] command` key that agent-hud could replace, restore or delete, so the only safe action
// is to leave the user's document untouched and say why. The message names the host and the shape
// so users (and tests) can recognize it, and never contains "internal error". The array is named
// where it is written: the section's own `[[section]]` header, an array given to the section as
// its value, or a table on the way to the section (`[[ui]]`), for which the advice differs.
//
// A table on the way to the section that is written as an inline table (`ui = { ... }`) is not an
// unmanageable status line — there is none — but a place agent-hud cannot write one; that refusal
// is tomlSectionWireRefusal, and only wire needs it.
func errUnmanageableStatusLine(h commandHost, settingsPath string, raw []byte, cmd string) error {
	section := commandHostTOMLSection(h.id)
	dotted := strings.Join(section, ".")
	var msg string
	_, shape, _ := parseTomlLayoutCommand(raw, section, "command")
	arrayAt := tomlArrayPrefix(raw, section)
	switch {
	case shape == tomlShapeInline:
		where := fmt.Sprintf("%s is written inside a larger inline table", dotted)
		if tomlSectionIsOwnInlineTable(string(raw), section) {
			where = fmt.Sprintf("%s is written as an inline table over several lines", dotted)
		}
		msg = fmt.Sprintf("cannot manage %s status line in %s: %s, which agent-hud cannot edit line by line; rewrite it as a single [%s] table with command = \"...\" (or as a one-line inline table) to wire it, or remove it manually to unwire",
			h.id, settingsPath, where, dotted)
	case len(arrayAt) > 0 && len(arrayAt) < len(section):
		// The array is a table on the way to the section (`[[ui]]`): the status line has no
		// table of its own at all, so the advice is about that table.
		arrays := strings.Join(arrayAt, ".")
		msg = fmt.Sprintf("cannot manage %s status line in %s: %s is an array of tables, so there is no single [%s] table agent-hud could address; write %s as a single [%s] table to wire it, or remove the status line manually to unwire",
			h.id, settingsPath, arrays, dotted, arrays, arrays)
	case arrayWrittenAsHeader(string(raw), section):
		msg = fmt.Sprintf("cannot manage %s status line in %s: [[%s]] is an array of tables, which agent-hud cannot edit safely; convert it to a single [%s] table with command = \"...\" to wire it, or remove it manually to unwire",
			h.id, settingsPath, dotted, dotted)
	default:
		msg = fmt.Sprintf("cannot manage %s status line in %s: %s is an array of tables (%s = [ ... ]), which agent-hud cannot edit safely; convert it to a single [%s] table with command = \"...\" to wire it, or remove it manually to unwire",
			h.id, settingsPath, dotted, dotted, dotted)
	}
	if cmd != "" {
		msg += fmt.Sprintf(" (command %q is left untouched)", cmd)
	}
	return errors.New(msg)
}

// tomlArrayPrefix returns the shortest prefix of section whose value in raw is an array — an
// array of tables (`[[ui]]`, `status_line = [{ ... }]`) or of anything else — or nil when none is.
func tomlArrayPrefix(raw []byte, section []string) []string {
	var doc map[string]any
	if _, err := toml.Decode(string(raw), &doc); err != nil {
		return nil
	}
	for n := 1; n <= len(section); n++ {
		if v, ok := tomlValueAt(doc, section[:n]); ok && tomlIsArray(v) {
			return section[:n]
		}
	}
	return nil
}

func tomlIsArray(v any) bool {
	_, a := v.([]any)
	_, b := v.([]map[string]any)
	return a || b
}

// arrayWrittenAsHeader reports whether section is written as an array-of-tables header (`[[s]]`).
func arrayWrittenAsHeader(src string, section []string) bool {
	for _, sec := range parseTomlLayout(src).sections {
		if sec.isArray && equalPath(sec.path, section) {
			return true
		}
	}
	return false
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
	// tomlShapeInline: the section is a table in the decoded document, but not one the line editor
	// can reach (see tomlStatusLineAddressable): it is an inline table spread over several lines,
	// or it sits inside a larger inline table (`ui = { status_line = { command = "..." } }`). No
	// line holds the table's keys on their own, and a key appended under a new `[section]` header
	// would define the table a second time, which TOML rejects. The decoded command is still
	// reported, but the shape is never claimed or edited.
	tomlShapeInline
	// tomlShapeAmbiguous: the document holds a status line in BOTH slots a host may read (Qwen's
	// top-level `statusLine` for the next-generation CLI and `ui.statusLine` for the classic one)
	// and they do not all carry agent-hud's own command. Which slot the host honors cannot be told
	// from the file, so no entry point claims or edits it; see errAmbiguousQwenStatusLine. (The
	// name is historical: the enum started out describing TOML sections only.)
	tomlShapeAmbiguous
)

// unmanageable reports whether shape is one agent-hud refuses to edit.
func (shape tomlStatusLineShape) unmanageable() bool {
	return shape == tomlShapeArray || shape == tomlShapeInline
}

// ambiguous reports whether the document holds status lines in more than one slot of one host and
// agent-hud cannot tell which one the host reads.
func (shape tomlStatusLineShape) ambiguous() bool {
	return shape == tomlShapeAmbiguous
}

// errAmbiguousQwenStatusLine is the refusal for a Qwen settings.json that holds a status line under
// BOTH keys: the top-level `statusLine` the next-generation CLI reads and `ui.statusLine` the
// classic one reads. The two generations share the file, so which one the installed CLI honors
// cannot be told from the document, and managing either would leave the other in place: the
// exit-3 protection, the --replace backup and doctor's wired flag would all be void for the slot
// that is actually read. Like errUnmanageableStatusLine it is an explained refusal that names both
// keys and what to do, and never an "internal error". The document is left byte-identical.
func errAmbiguousQwenStatusLine(settingsPath string, raw []byte) error {
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(raw, &doc); err != nil {
		return errors.New("cannot manage qwen status line: the settings file is not a JSON object")
	}
	_, top, nested := qwenStatusLineSlots(doc)
	var msg string
	switch {
	case top.present && nested.present:
		msg = fmt.Sprintf("cannot manage qwen status line in %s: both statusLine (read by @qwen-code/cli 1.0) and ui.statusLine (read by classic Qwen Code 0.x) are configured, and agent-hud cannot tell which Qwen generation reads this file; keep the one your Qwen version uses and remove the other, then run wire again", settingsPath)
	default:
		msg = fmt.Sprintf("cannot manage qwen status line in %s: statusLine and ui.statusLine are both configured; keep the one your Qwen version uses and remove the other, then run wire again", settingsPath)
	}
	return errors.New(msg)
}

// parseTomlLayoutCommand reads section.key from a TOML document and reports in which shape the
// section is written. For tomlShapeArray the returned command is the key's value found inside the
// first array element that carries it (possibly empty) so callers can report the owner, but it is
// NOT the documented status-line setting.
//
// A table that decodes but is written where the line editor cannot reach it is tomlShapeInline,
// whether or not it holds the key: adding the key there is as impossible as replacing it.
func parseTomlLayoutCommand(raw []byte, section []string, key string) (string, tomlStatusLineShape, error) {
	var doc map[string]any
	if _, err := toml.Decode(string(raw), &doc); err != nil {
		return "", tomlShapeNone, err
	}
	cmd, shape := walkTomlStatusLine(doc, section, key)
	if shape != tomlShapeArray && !tomlStatusLineAddressable(string(raw), section, key) {
		if _, ok := tomlTableAt(doc, section); ok {
			shape = tomlShapeInline
		}
	}
	return cmd, shape, nil
}

// tomlStatusLineAddressable reports whether the TOML line editor can reach the table at section.
// It can when the table, or anything under it, is written on lines of its own: the key itself
// (under a `[section]` header, or as a dotted key), a header for the section or for one of its
// subtables, a dotted key that reaches inside it — setKey has a step for each, and the last step
// appends a fresh `[section]` header. It cannot when the table is an inline table that spans
// several lines, or sits inside a larger inline table (`ui = { status_line = { command = ... } }`):
// an inline table of its own on ONE line is the only inline shape the editor edits in place.
func tomlStatusLineAddressable(src string, section []string, key string) bool {
	doc := parseTomlLayout(src)
	full := append(append([]string(nil), section...), key)
	for _, a := range doc.assignments {
		if a.inArrayTable {
			continue
		}
		if equalPath(a.fullPath, full) || (equalPath(a.fullPath, section) && a.startLine == a.endLine) {
			return true
		}
		if hasPathPrefix(a.fullPath, section) && len(a.fullPath) > len(section) {
			return true
		}
	}
	for _, sec := range doc.sections {
		if equalPath(sec.path, section) && !sec.isArray {
			return true
		}
		if hasPathPrefix(sec.path, section) {
			return true
		}
	}
	return false
}

// tomlSectionIsOwnInlineTable reports whether section is written as an inline table of its own
// that spans several lines (`status_line = {` ... `}`), as opposed to one nested in a larger
// inline table. Only the wording of the refusal depends on the difference.
func tomlSectionIsOwnInlineTable(src string, section []string) bool {
	for _, a := range parseTomlLayout(src).assignments {
		if equalPath(a.fullPath, section) {
			return true
		}
	}
	return false
}

// tomlTableAt returns the table at path in a decoded TOML document.
func tomlTableAt(node any, path []string) (map[string]any, bool) {
	for _, seg := range path {
		m, ok := node.(map[string]any)
		if !ok {
			return nil, false
		}
		if node, ok = m[seg]; !ok {
			return nil, false
		}
	}
	m, ok := node.(map[string]any)
	return m, ok
}

// tomlSectionWireRefusal explains why wire cannot give host h a status line while its settings
// raw hold nothing of the status-line section yet. agent-hud would then append a [section] table
// header (the last step of setKey), which TOML allows only under a parent table that is open to
// extension: one written with a header of its own, or created by dotted keys. A parent written as
// an inline table is closed when its line ends — TOML does not let a header add a table to it —
// and a parent that is no table at all cannot take the entry either. The TOML reader agent-hud
// uses accepts the former, so without this check the file would be written and a stricter reader,
// the host's, would reject it. The refusal names what to rewrite; the settings file, the backups
// and the lock are left as they are.
//
// Only a section below another table can be refused (grok's ui.status_line), and only while
// nothing of the section is written: where the key, a dotted key or a header exists it is edited
// in place, whatever the parent looks like.
func tomlSectionWireRefusal(h commandHost, settingsPath string, raw []byte) error {
	section := commandHostTOMLSection(h.id)
	if len(section) < 2 || tomlStatusLineAddressable(string(raw), section, "command") {
		return nil
	}
	var doc map[string]any
	if _, err := toml.Decode(string(raw), &doc); err != nil {
		return nil // the caller has read the document already and reports this
	}
	layout := parseTomlLayout(string(raw))
	for n := 1; n < len(section); n++ {
		parent := section[:n]
		value, present := tomlValueAt(doc, parent)
		if !present {
			continue
		}
		dotted := strings.Join(parent, ".")
		if _, isTable := value.(map[string]any); !isTable {
			return fmt.Errorf("cannot wire %s status line in %s: %s is %s, not a table, so there is no place for a [%s] entry; write %s as a [%s] table, or remove it, and run wire again",
				h.id, settingsPath, dotted, tomlValueKind(value), strings.Join(section, "."), dotted, dotted)
		}
		if tomlPathIsInlineTable(layout, parent) {
			return fmt.Errorf("cannot wire %s status line in %s: %s is written as an inline table (%s = { ... }), which TOML does not let a [%s] table extend; write %s with a [%s] table header instead and run wire again",
				h.id, settingsPath, dotted, dotted, strings.Join(section, "."), dotted, dotted)
		}
	}
	return nil
}

// tomlValueAt returns the value at path in a decoded TOML document.
func tomlValueAt(doc map[string]any, path []string) (any, bool) {
	var node any = doc
	for _, seg := range path {
		m, ok := node.(map[string]any)
		if !ok {
			return nil, false
		}
		if node, ok = m[seg]; !ok {
			return nil, false
		}
	}
	return node, true
}

// tomlValueKind names the kind of a decoded TOML value for a message.
func tomlValueKind(v any) string {
	switch v.(type) {
	case string:
		return "a string"
	case bool:
		return "a boolean"
	case int64, float64:
		return "a number"
	case time.Time:
		return "a date-time"
	case []any, []map[string]any:
		return "an array"
	}
	return "a value"
}

// tomlPathIsInlineTable reports whether path is assigned as an inline table in doc — written on
// one line or spread over several — as opposed to being defined by a table header or by dotted keys.
func tomlPathIsInlineTable(doc *tomlLayout, path []string) bool {
	for _, a := range doc.assignments {
		if a.inArrayTable || !equalPath(a.fullPath, path) {
			continue
		}
		if assignmentHoldsInlineTable(doc.lines[a.startLine]) {
			return true
		}
	}
	return false
}

// assignmentHoldsInlineTable reports whether the assignment on line gives an inline table as its
// value, on that line or on the lines below it.
func assignmentHoldsInlineTable(line string) bool {
	_, eq, ok := parseAssignmentLHS(line)
	if !ok {
		return false
	}
	i := eq + 1
	for i < len(line) && (line[i] == ' ' || line[i] == '\t') {
		i++
	}
	return i < len(line) && line[i] == '{'
}

// tomlExtendsInlineTable reports whether the document holds a table header or a dotted key that
// reaches into a table written as an inline table (`ui = { … }` followed by `[ui.status_line]`).
// TOML forbids both — an inline table is closed when its line ends — and the reader agent-hud
// uses accepts both, so the editors check for themselves that they never write one.
func tomlExtendsInlineTable(src string) bool {
	doc := parseTomlLayout(src)
	for _, sec := range doc.sections {
		if tomlPathExtendsInlineTable(doc, sec.path) {
			return true
		}
	}
	for _, a := range doc.assignments {
		if len(a.fullPath) > len(a.section)+1 && tomlPathExtendsInlineTable(doc, a.fullPath) {
			return true
		}
	}
	return false
}

// tomlPathExtendsInlineTable reports whether a proper ancestor of path is an inline table.
func tomlPathExtendsInlineTable(doc *tomlLayout, path []string) bool {
	for n := 1; n < len(path); n++ {
		if tomlPathIsInlineTable(doc, path[:n]) {
			return true
		}
	}
	return false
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
	existingCmd, _, shape, hasExisting, err := s.readCommandHostCommand(h, existing)
	if err != nil {
		return port.WireResult{}, fmt.Errorf("parse %s: %w", sp, err)
	}
	// A status line in a shape the editor cannot reach (an array of tables, an inline table) cannot
	// be edited by path. This is checked BEFORE the foreign guard on purpose: exit 3 /
	// ErrForeignStatusLine promises "re-run with --replace", and for these shapes --replace cannot
	// work (appending [status_line] next to [[status_line]] or to `ui = { status_line = {...} }` is
	// a TOML redefinition, and editing inside such a construct would touch a line agent-hud does not
	// own). So refuse with the accurate explanation instead, and leave the document and the backup
	// directory untouched. The same holds for a Qwen document holding both of its status-line
	// slots: --replace would manage one and leave the other, whichever the host reads.
	if shape.unmanageable() {
		return port.WireResult{}, errUnmanageableStatusLine(h, sp, existing, existingCmd)
	}
	if shape.ambiguous() {
		return port.WireResult{}, errAmbiguousQwenStatusLine(sp, existing)
	}
	// An existing status line that is not agent-hud's own command — a third-party command, a user
	// preset, an explicit null — is replaced only with --replace.
	if hasExisting && !opts.Replace {
		return port.WireResult{}, port.ErrForeignStatusLine
	}
	// Nothing of the status line is written yet and the table it goes into would have to be
	// appended under a parent that cannot take it (grok's ui, written as an inline table): refuse
	// here too, before any backup or edit, for the same reason as above — --replace cannot work,
	// and the edit would make a file a stricter TOML reader than agent-hud's rejects.
	if err := tomlSectionWireRefusal(h, sp, existing); err != nil {
		return port.WireResult{}, err
	}

	cmdStr := formatRenderCommand(bin, h.id)
	updated, err := renderCommandHostDocument(h, existing, cmdStr)
	if err != nil {
		return port.WireResult{}, err
	}
	// Verify the edited document in memory BEFORE any backup or disk mutation.
	verifyCmd, verifyForeign, verifyShape, _, err := s.readCommandHostCommand(h, updated)
	if err != nil {
		return port.WireResult{}, fmt.Errorf("internal error: edited %s failed validation: %w", sp, err)
	}
	if verifyCmd != cmdStr || verifyForeign || verifyShape.unmanageable() || verifyShape.ambiguous() {
		return port.WireResult{}, fmt.Errorf("internal error: edited %s did not yield the expected command (%q)", sp, verifyCmd)
	}

	// Only an existing status line that is not agent-hud's own needs a backup; re-wiring agent-hud's
	// own command is a plain idempotent update. The backup is keyed by the settings file, so the
	// rollback below puts back the record of THIS file and no other.
	var prevBackup []byte
	hadPrevBackup := false
	backupPath := ""
	if hasExisting {
		if prev, pErr := os.ReadFile(s.backupPath(h.id, realTarget)); pErr == nil {
			prevBackup = prev
			hadPrevBackup = true
		}
		// The backup also records the document written in place of the previous one: unwire
		// compares the settings file with it to recognize "untouched since the wire".
		if backupPath, err = s.writeCommandHostBackup(h.id, realTarget, existing, existingCmd, updated); err != nil {
			return port.WireResult{}, fmt.Errorf("backup previous statusLine: %w", err)
		}
	}

	if err := writeAtomicWithPerm(realTarget, []byte(updated), perm); err != nil {
		if backupPath != "" {
			if hadPrevBackup {
				_ = writeAtomicWithPerm(backupPath, prevBackup, 0o600)
			} else {
				_ = os.Remove(backupPath) // #nosec G703 -- the backup agent-hud wrote a moment ago, under its own data directory
			}
		}
		return port.WireResult{}, err
	}

	return port.WireResult{
		Host:         h.id,
		SettingsPath: sp,
		Command:      cmdStr,
		BackupPath:   backupPath,
		Replaced:     hasExisting,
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
		// The one blank line that separated the header from what precedes it goes with it, as
		// deleteSubtable does, so no gap is left behind in the middle of a document. Blank lines
		// of the user's own, a run of several in front of the header, stay where they are.
		start := sec.startLine
		if doc.blankSeparatorBefore(start) {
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
		// …and with the one rule that parser does not enforce, so that an edit can never be the
		// reason a host stricter than agent-hud's reader rejects the file. (A header of the
		// user's own that already extends an inline table is left as it is.)
		if tomlExtendsInlineTable(out) && !tomlExtendsInlineTable(string(existing)) {
			return nil, fmt.Errorf("internal error: edited TOML for %s adds a table to an inline table, which TOML does not allow; nothing was written", h.id)
		}
		return []byte(out), nil

	case kindJSONNested:
		doc, err := parseSettingsObjectLoose(existing)
		if err != nil {
			return nil, err
		}
		entry := mustJSON(map[string]any{
			"type":              "command",
			"command":           cmd,
			"respectUserColors": true,
		})
		// Written to the slot the document already uses (qwenStatusLineSlots): the top-level key
		// when the document has one, `ui.statusLine` otherwise, which is also where a fresh file
		// gets it.
		_, top, _ := qwenStatusLineSlots(doc)
		if top.present {
			doc["statusLine"] = entry
			return marshalSettingsDoc(doc)
		}
		ui := parseNested(doc, "ui")
		ui["statusLine"] = entry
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
	curCmd, foreign, shape, existing, err := s.readCommandHostCommand(h, raw)
	if err != nil {
		return port.UnwireResult{}, fmt.Errorf("parse %s: %w", sp, err)
	}
	// Data-loss guard for a status line in a shape the editor cannot reach, checked BEFORE the
	// foreign guard. An array of tables is not a table, so it used to read as command "" and pass
	// the ownership guard; the editor then matched the `command` key INSIDE the user's array element
	// by path and deleted it. An inline table (`ui = { status_line = { command = ... } }`) went the
	// other way: the editor found no line of its own and changed nothing, while unwire reported
	// success. agent-hud never writes these shapes, so it refuses here and leaves the document
	// byte-identical — also when the entry holds agent-hud's own command (a silent "unwired" would
	// be a false success) and also when it holds a third-party command (ErrForeignStatusLine would
	// promise a --replace that cannot work for this shape). One accurate explanation for every
	// entry point. A Qwen document with status lines in both of its slots is refused the same way,
	// unless every copy is agent-hud's own, which is cleaned up below.
	if shape.unmanageable() {
		return port.UnwireResult{}, errUnmanageableStatusLine(h, sp, raw, curCmd)
	}
	if shape.ambiguous() {
		return port.UnwireResult{}, errAmbiguousQwenStatusLine(sp, raw)
	}
	// A status line that is present and not agent-hud's own is somebody else's: a third-party
	// command, a user preset, an explicit null. unwire never touches it.
	if foreign || (existing && curCmd == "") {
		return port.UnwireResult{}, port.ErrForeignStatusLine
	}

	// A --replace backup is only undone while agent-hud's own command is still in the file: that is
	// the one state in which restoring the previous status line reverts something agent-hud did.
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
	// The record is looked up by (host, settings file). A record for another settings file of the
	// same host reads as "no backup" and is never touched — neither removed nor set aside.
	previous, prevCmd, recorded, ok, legacy, bp, bErr := s.readCommandHostBackup(h.id, realTarget)
	if bErr != nil {
		skipErr = bErr
	} else if ok && legacy {
		// A legacy record (written by a build that did not know which settings file it backed up)
		// cannot be told from another config directory's record. It counts as ours only when the
		// current file is still what a wire made of the backup; otherwise it is treated exactly
		// like a record for another target — nothing restored, nothing removed, nothing set aside.
		if same, _ := s.legacyBackupMatchesCurrent(h, raw, previous, recorded, curCmd); !same {
			ok, bp = false, ""
		}
	}
	if ok {
		if backupCmd, vErr := s.restorableCommandHostBackupCommand(h, previous); vErr != nil {
			skipErr = vErr
		} else {
			var restoredDoc []byte
			var rErr error
			if legacy {
				// Only replayed, never transplanted (see above).
				restoredDoc, rErr = previous, nil
			} else {
				// Strip our entry from the CURRENT file first. Unlike every other step of the
				// restore this is about the live settings document, which the plain-removal
				// fallback below edits the same way, so a failure here stays a hard error rather
				// than degrading to "skip backup".
				if _, sErr := removeCommandHostEntry(h, raw); sErr != nil {
					return port.UnwireResult{}, sErr
				}
				restoredDoc, rErr = s.restoreCommandHostBackup(h, raw, previous, recorded, curCmd)
			}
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
	// "Unwired" must be true: whatever path produced the document, no status-line command of
	// agent-hud's may be left in it (a hand-made second copy of the entry, say). A document that
	// still carries one is never written; this is a defect of the editor, not a state to report.
	if left, lErr := s.agentHUDCommandsLeft(h, updated); lErr != nil || left > 0 {
		if lErr != nil {
			return port.UnwireResult{}, fmt.Errorf("internal error: unwired %s failed validation: %w", sp, lErr)
		}
		return port.UnwireResult{}, fmt.Errorf("internal error: unwiring %s would leave agent-hud's command in %s; nothing was written", h.id, sp)
	}

	if err := writeAtomicWithPerm(realTarget, updated, perm); err != nil {
		return port.UnwireResult{}, err
	}
	if restored {
		// The record that was used goes with the restore; a legacy record for another target was
		// never read, so it is never the one removed here.
		_ = os.Remove(bp) // #nosec G703 -- the backup of this settings file that agent-hud has just restored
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

// legacyBackupMatchesCurrent reports whether the current file is still the document a wire made
// of the legacy backup's previous document: equal to the recorded wire (when the record has one)
// or to agent-hud's command rendered over it, compared as unchangedSinceWire does. It is the one
// witness through which a legacy per-host record — which cannot say which settings file it
// belongs to — may be restored; it is then replayed as is and never transplanted.
func (s *JSONSettingsStore) legacyBackupMatchesCurrent(h commandHost, current, previous, recorded []byte, curCmd string) (bool, error) {
	if len(recorded) > 0 {
		if same, _ := unchangedSinceWire(h, current, recorded); same {
			return true, nil
		}
	}
	wired, err := renderCommandHostDocument(h, previous, curCmd)
	if err != nil {
		return false, fmt.Errorf("backup does not take agent-hud's command: %w", err)
	}
	return unchangedSinceWire(h, current, wired)
}

// restorableCommandHostBackupCommand checks that previous can serve as this host's backup: it must
// parse in the host's format and hold a status line that is not agent-hud's own — a third-party
// command, or a value without a command (a user preset, an explicit null, `type = "disabled"`, a
// table with only the user's keys), which wire backs up the same way. Only a backup that holds
// agent-hud's own command, or a status line in a shape the editor cannot reach, is rejected. An
// error is always a defect of the backup, never of the current settings file.
func (s *JSONSettingsStore) restorableCommandHostBackupCommand(h commandHost, previous []byte) (string, error) {
	backupCmd, backupForeign, shape, backupExisting, err := s.readCommandHostCommand(h, previous)
	if err != nil {
		return "", err
	}
	if shape.unmanageable() || shape.ambiguous() || !backupExisting || (backupCmd != "" && !backupForeign) {
		// Rejected: a status line in a shape that cannot be edited; one whose slot cannot be told;
		// no status line at all (wire never backs that up); or agent-hud's OWN command, which a
		// restore would put back in place of the user's status line.
		return "", errors.New("backup does not contain a previous statusLine that could be restored")
	}
	return backupCmd, nil
}

// restoreCommandHostBackup returns the document that reinstates the previous status line stored in
// previous (the byte-exact backed-up document: a third-party command, or a value without a command,
// a preset or a null) on top of current, which still holds agent-hud's entry written with curCmd.
// recorded is the document the wire noted in the backup as written in place of previous, or nil for
// a backup that predates that record.
//
// The backup is replayed verbatim, so that comments and formatting come back untouched, when the
// current file is still what wire made of it, whitespace aside. Two documents bear witness to
// that, and either one is enough:
//
//   - recorded, what the wire itself wrote. It is compared first and as is, so that the verdict
//     does not depend on the renderer that happens to run at unwire time. Judged by re-rendering
//     alone, a file wired by an earlier version and untouched since is "changed" as soon as a
//     later version edits the file differently on wire, and whatever that earlier wire had dropped
//     from agent-hud's own lines is lost for good by the transplant.
//   - agent-hud's command rendered into the backed-up document with the current renderer. That is
//     the only witness a backup that predates the record has, and it also covers a file that a
//     re-wire over agent-hud's own command left behind, which the record no longer describes.
//
// Anything else made since, a setting or a comment anywhere in the file, means the document is no
// longer the wire's doing and only the status-line entry is transplanted into it. (The two
// documents used to be compared with the entry removed from both; removing an entry takes the
// comments on its lines along, so a comment edited there looked like no change and the edit was
// reverted by the replay.) Every error describes a defect of the backup.
func (s *JSONSettingsStore) restoreCommandHostBackup(h commandHost, current, previous, recorded []byte, curCmd string) ([]byte, error) {
	if len(recorded) > 0 {
		// A record that cannot be compared with the file is ignored rather than reported: the
		// re-render below still decides, exactly as it does for a backup without a record.
		if same, _ := unchangedSinceWire(h, current, recorded); same {
			return previous, nil
		}
	}
	wired, err := renderCommandHostDocument(h, previous, curCmd)
	if err != nil {
		return nil, fmt.Errorf("backup does not take agent-hud's command: %w", err)
	}
	same, err := unchangedSinceWire(h, current, wired)
	if err != nil {
		return nil, fmt.Errorf("backup is not comparable with the current settings: %w", err)
	}
	if same {
		return previous, nil
	}
	transplanted, err := restoreCommandHostEntry(h, current, previous)
	if err != nil {
		return nil, err
	}
	// The transplant must yield a file the host can parse and that carries the previous status
	// line: the same command as the backup, or — for a backup without a command, a preset or a
	// null — a status line that is present and without a command, the same way.
	backupCmd, _, _, backupExisting, _ := s.readCommandHostCommand(h, previous)
	gotCmd, _, gotShape, gotExisting, err := s.readCommandHostCommand(h, transplanted)
	if err != nil || gotCmd != backupCmd || gotShape.unmanageable() || gotShape.ambiguous() || gotExisting != backupExisting || isAgentHUDCommand(gotCmd) {
		return nil, fmt.Errorf("restored settings would not carry the previous statusLine (got %q, err=%v)", gotCmd, err)
	}
	return transplanted, nil
}

// unchangedSinceWire reports whether current is still the document wired: equal line by line with
// every line trimmed and blank lines dropped. For the TOML hosts it adds a second, value-level
// check. sameSettingsDocument trims every line, but inside a multi-line string (triple-quoted)
// leading whitespace and blank lines are part of the VALUE. An edit there therefore looks like
// "nothing changed" and the stale backup would be replayed over it; the decoded values differ, so
// the transplant path is taken instead.
//
// This refines the textual check rather than replacing it: comment, quoting and key-order edits
// decode identically, and the textual check keeps them significant. An error means wired does not
// decode; current was read by the caller already.
func unchangedSinceWire(h commandHost, current, wired []byte) (bool, error) {
	if !sameSettingsDocument(current, wired) {
		return false, nil
	}
	if h.kind != kindTOMLSection {
		return true, nil
	}
	return sameTomlValues(current, wired)
}

// agentHUDCommandsLeft counts the status-line entries of doc that carry agent-hud's own command.
// A JSON reader honors the last of duplicate names, so readCommandHostCommand reports one command
// for the document however many entries there are; this looks at every copy — and, for a host with
// two status-line slots (Qwen), at both of them, so that an entry in the slot the host does not
// read is still found and "unwired" means none is left in the file.
func (s *JSONSettingsStore) agentHUDCommandsLeft(h commandHost, doc []byte) (int, error) {
	if len(strings.TrimSpace(string(doc))) == 0 {
		return 0, nil
	}
	if h.kind != kindJSONC {
		if h.kind == kindJSONNested {
			var parsed map[string]json.RawMessage
			if err := json.Unmarshal(doc, &parsed); err != nil {
				return 0, err
			}
			_, top, nested := qwenStatusLineSlots(parsed)
			left := 0
			for _, slot := range []qwenSlot{top, nested} {
				if slot.present && isAgentHUDCommand(extractStatusLineCommand(slot.value)) {
					left++
				}
			}
			return left, nil
		}
		cmd, _, shape, _, err := s.readCommandHostCommand(h, doc)
		if err != nil || shape.unmanageable() {
			return 0, err
		}
		if isAgentHUDCommand(cmd) {
			return 1, nil
		}
		return 0, nil
	}
	src, _ := jsonc.StripBOM(doc)
	parsed, err := jsonc.Parse(src)
	if err != nil {
		return 0, err
	}
	obj, ok := parsed.Value.(*hujson.Object)
	if !ok {
		return 0, fmt.Errorf("settings root is not a JSON object")
	}
	left := 0
	for i := range obj.Members {
		if lit, ok := obj.Members[i].Name.Value.(hujson.Literal); !ok || lit.String() != "statusLine" {
			continue
		}
		if isAgentHUDCommand(statusLineCommandOf(obj.Members[i].Value.Pack())) {
			left++
		}
	}
	return left, nil
}

// statusLineCommandOf reads the command out of a packed statusLine value; "" when there is none.
// A packed value keeps the comments and the whitespace of the document, which encoding/json
// rejects: it is standardized first, or a hand-made copy with a comment inside would read as
// "no command" and survive an unwire that reports success.
func statusLineCommandOf(packed []byte) string {
	if std, err := jsonc.StandardizeToJSON(packed); err == nil {
		packed = std
	}
	return strings.TrimSpace(extractStatusLineCommand(packed))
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
		own := commandHostOwnKeys(h.id)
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
		// Remove the entry from every slot that carries agent-hud's own command. Normally that is
		// the one managed slot (qwenStatusLineSlots); a file that an earlier build, which only ever
		// read `ui.statusLine`, left with agent-hud in both has both cleaned here, which is the
		// only way such a file becomes unwired. A third-party entry in the other slot is not ours
		// and stays — unwire refuses such a document before it gets here.
		_, top, nested := qwenStatusLineSlots(doc)
		if top.present && isAgentHUDCommand(extractStatusLineCommand(top.value)) {
			delete(doc, "statusLine")
		}
		ui := parseNested(doc, "ui")
		if nested.present && isAgentHUDCommand(extractStatusLineCommand(nested.value)) {
			delete(ui, "statusLine")
		}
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
// differences that the editors may normalize (indentation, blank lines, trailing newline).
//
// For the TOML hosts this alone is NOT sufficient to conclude "nothing else changed": the
// normalization also discards whitespace inside multi-line strings, where it is significant.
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
// with the two adjustments that type makes necessary: time.Time is compared with Equal (decoding
// keeps the written offset, so DeepEqual reports the same instant written as "Z" and as "-07:00"
// as different values), and two NaN are the same value (NaN is not equal to itself, so a document
// holding one anywhere would never compare equal to its own rendering). Every other float64 is
// compared as before, with ==.
func tomlValuesEqual(a, b any) bool {
	switch x := a.(type) {
	case time.Time:
		y, ok := b.(time.Time)
		return ok && x.Equal(y)
	case float64:
		y, ok := b.(float64)
		return ok && (x == y || (math.IsNaN(x) && math.IsNaN(y)))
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

// restoreCommandHostEntry puts the previous status-line entry from backup (a third-party command,
// or a value without a command: a preset, a null, `type = "disabled"`) back into current, which
// holds agent-hud's own entry, leaving every other current setting and comment in place.
//
// For TOML and JSONC the backed-up values go back into the very lines agent-hud's occupy (they
// are the same lines: wire replaced the values in place). The entry keeps its position in the
// document, with the comments around it, whatever has been made of them since the wire; only the
// values are the backup's. The strict-JSON hosts (qwen, cursor) are written out again by the
// encoder, as wire writes them; those files cannot hold comments.
func restoreCommandHostEntry(h commandHost, current, backup []byte) ([]byte, error) {
	switch h.kind {
	case kindTOMLSection:
		section := commandHostTOMLSection(h.id)
		table, err := commandHostBackupTable(backup, section)
		if err != nil {
			return nil, err
		}
		// agent-hud's values occupy the lines the backed-up ones did, so they are put back there,
		// one for one: the table stays where the user has it, with its header, its comments and
		// whatever else lives in it. (Taking the keys out first emptied the table, and its header
		// went with them; the table then came back at the end of the file without either.)
		out := parseTomlLayout(string(current))
		// A key agent-hud added that the backup does not have (grok's type) goes.
		var added []string
		for _, k := range commandHostOwnKeys(h.id) {
			if _, ok := table[k]; !ok {
				added = append(added, k)
			}
		}
		if len(added) > 0 {
			out.deleteInlineTableKeys(section, added)
			for _, k := range added {
				out.deleteKeyExact(append(append([]string(nil), section...), k))
			}
		}
		// Only agent-hud's own keys are put back, in the order wire writes them (grok's type before
		// its command). A sibling that merely shares the name of one of them is the user's: kimi's
		// `type` is not a key agent-hud ever writes, so it keeps whatever the user made of it while
		// wired, an edit as well as a deletion.
		own := commandHostOwnKeys(h.id)
		for _, key := range []string{"type", "command"} {
			if !containsString(own, key) {
				continue
			}
			v, ok := table[key]
			if !ok {
				continue
			}
			expr, qErr := tomlValueExprAsWritten(backup, section, key, v)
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
		// The backed-up value goes back into the slot it came from (qwenStatusLineSlots decides
		// for both documents the same way). Only a key the backup HAS is written: an absent key
		// must not become "statusLine": <empty>, which is not JSON. agent-hud's entry in the other
		// slot — left by an earlier build that only read `ui.statusLine` — is taken out, so that
		// the restored file carries agent-hud nowhere.
		_, oldTop, oldNested := qwenStatusLineSlots(old)
		_, curTop, curNested := qwenStatusLineSlots(cur)
		if oldTop.present {
			cur["statusLine"] = oldTop.value
			if curNested.present && isAgentHUDCommand(extractStatusLineCommand(curNested.value)) && !oldNested.present {
				ui := parseNested(cur, "ui")
				delete(ui, "statusLine")
				if len(ui) > 0 {
					cur["ui"] = mustJSON(ui)
				} else {
					delete(cur, "ui")
				}
			}
			return marshalSettingsDoc(cur)
		}
		if !oldNested.present {
			return nil, fmt.Errorf("backup lacks statusLine")
		}
		ui := parseNested(cur, "ui")
		ui["statusLine"] = oldNested.value
		cur["ui"] = mustJSON(ui)
		if curTop.present && !oldTop.present && isAgentHUDCommand(extractStatusLineCommand(curTop.value)) {
			delete(cur, "statusLine")
		}
		return marshalSettingsDoc(cur)

	case kindJSONC:
		// Carry the backed-up statusLine object (comments and all) into the current JSONC document.
		// The backup is the settings file byte for byte, so it may carry the UTF-8 BOM the editors
		// strip (and write back); strip it here too or every restore of such a file would fail.
		// A duplicated statusLine resolves to the LAST member, the one the reader honors.
		src, _ := jsonc.StripBOM(bytes.Clone(backup))
		doc, err := jsonc.Parse(src)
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
			}
		}
		if previousValue == nil {
			return nil, fmt.Errorf("backup lacks statusLine")
		}
		transplanted, err := jsonc.SetTopLevelValue(current, "statusLine", previousValue.Pack(), lead)
		if err != nil {
			return nil, err
		}
		// The swap above replaces the LAST statusLine, the one a reader honors. A second copy of
		// agent-hud's entry made by hand would stay in the document in front of it, still naming
		// agent-hud; every copy that carries agent-hud's command goes with the one that was swapped.
		return jsonc.DeleteTopLevelKeyMatching(transplanted, "statusLine", func(packed []byte) bool {
			return isAgentHUDCommand(statusLineCommandOf(packed))
		})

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

// commandHostBackupTable decodes the status-line table section of a backed-up TOML document.
func commandHostBackupTable(backup []byte, section []string) (map[string]any, error) {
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
	return table, nil
}

// tomlValueExprAsWritten returns the value of section.key as the backup spells it, so that a
// restored entry keeps the quoting the user chose ("…", '…'). It falls back to rendering the
// decoded value when the text cannot be found in the backup or does not read back as that value.
//
// Only a value written on one line is spelled as the backup spells it. A value spread over several
// lines cannot go back onto the one line agent-hud's value occupies, so it is rendered as a basic
// string with the same content.
func tomlValueExprAsWritten(backup []byte, section []string, key string, v any) (string, error) {
	doc := parseTomlLayout(string(backup))
	full := append(append([]string(nil), section...), key)
	for _, a := range doc.assignments {
		if a.startLine != a.endLine {
			continue // a value spread over several lines is rendered afresh
		}
		var text string
		switch {
		case equalPath(a.fullPath, full):
			text = assignmentValueText(doc.lines[a.startLine])
		case equalPath(a.fullPath, section):
			text = inlineTableValueText(doc.lines[a.startLine], key)
		}
		if text != "" && tomlTextReadsBackAs(text, v) {
			return text, nil
		}
	}
	return tomlValueExpr(v)
}

// assignmentValueText returns the value of the single-line assignment line without the comment at
// its end, or "" when line is not an assignment. The comment is found behind the whole value, not
// behind the right-hand side read on its own: a value that starts with three quotes would otherwise
// be taken for the closing delimiter of a multi-line string, and the comment would stay part of the
// value and be written a second time behind it.
func assignmentValueText(line string) string {
	if _, eq, ok := parseAssignmentLHS(line); ok {
		if comment := trailingTomlComment(line); comment != "" {
			line = strings.TrimSuffix(line, comment)
		}
		return strings.TrimSpace(line[eq+1:])
	}
	return ""
}

// inlineTableValueText returns the value written for key inside the single-line inline table
// assigned on line, or "" when there is none. The entry is found the way the editors find it
// (see inlineTableEntries), so a value with an odd number of quote characters is read whole, and
// a '}' in the comment behind the table does not cut it short.
func inlineTableValueText(line, key string) string {
	openIdx, closeIdx, ok := inlineTableBounds(line)
	if !ok {
		return ""
	}
	for _, part := range splitInlineTableEntries(line[openIdx+1 : closeIdx]) {
		if k, kEq, ok := parseAssignmentLHS(part); ok && len(k) == 1 && k[0] == key {
			return strings.TrimSpace(part[kEq+1:])
		}
	}
	return ""
}

// tomlTextReadsBackAs reports whether the TOML value text decodes to v.
func tomlTextReadsBackAs(text string, v any) bool {
	var doc map[string]any
	if _, err := toml.Decode("value = "+text, &doc); err != nil {
		return false
	}
	got, ok := doc["value"]
	return ok && tomlValuesEqual(got, v)
}
