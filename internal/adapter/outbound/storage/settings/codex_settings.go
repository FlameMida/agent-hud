package settings

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/BurntSushi/toml"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/paths"
	"github.com/FlameMida/agent-hud/internal/port"
)

const (
	codexMCPServerName  = "agent-hud"
	codexStatuslineTool = "statusline"
	codexFeatureFlag    = "tui_extensions_statusline"
	utf8BOM             = "\xef\xbb\xbf"
)

type codexProviderBackup struct {
	Host        string `json:"host"`
	BackedUpAt  string `json:"backedUpAt"`
	HadPrevious bool   `json:"hadPrevious"`
	Server      string `json:"server,omitempty"`
	Tool        string `json:"tool,omitempty"`
	Literal     string `json:"literal,omitempty"`
	// SettingsPath is the config.toml the provider was taken from, spelled as backupTargetKey
	// spells it. Records of earlier builds carry nothing; such a record cannot say which CODEX_HOME
	// it belongs to and is restored only while the file still carries agent-hud's own provider entry
	// (see unwireCodex).
	SettingsPath string `json:"settingsPath,omitempty"`
}

func (s *JSONSettingsStore) codexConfigPath() (string, error) {
	if dir := strings.TrimSpace(s.envVal("CODEX_HOME")); dir != "" {
		return filepath.Join(dir, "config.toml"), nil
	}
	home := paths.HomeDir(s.env)
	if home == "" {
		return "", fmt.Errorf("cannot resolve HOME/USERPROFILE for codex config.toml")
	}
	return filepath.Join(home, ".codex", "config.toml"), nil
}

// codexBackupPath is the backup file for the config.toml at target: one per CODEX_HOME, so that two
// config directories never overwrite each other's backup (see backupPath).
func (s *JSONSettingsStore) codexBackupPath(target string) string {
	return filepath.Join(paths.DataDir(s.env), "backups", BackupFileName("codex", target))
}

type codexParsedState struct {
	hasProvider      bool
	providerLiteral  string // e.g. "default"
	providerServer   string
	providerTool     string
	providerOurs     bool
	providerForeign  bool
	featureEnabled   bool
	hasMCPServer     bool
	mcpCommand       string
	mcpArgs          []string
	mcpEnabled       bool
	hasEnabledPlugin bool
}

func analyzeCodexTOML(raw string) (codexParsedState, error) {
	var st codexParsedState
	trimmed := strings.TrimPrefix(raw, utf8BOM)
	if strings.TrimSpace(trimmed) == "" {
		return st, nil
	}
	var doc map[string]any
	if _, err := toml.Decode(raw, &doc); err != nil {
		return st, err
	}

	// 1. Inspect features.tui_extensions_statusline
	if feat, ok := doc["features"].(map[string]any); ok {
		if b, ok := feat[codexFeatureFlag].(bool); ok && b {
			st.featureEnabled = true
		}
	}

	// 2. Inspect tui.status_line_provider
	if tui, ok := doc["tui"].(map[string]any); ok {
		if rawProv, exists := tui["status_line_provider"]; exists && rawProv != nil {
			st.hasProvider = true
			switch v := rawProv.(type) {
			case string:
				st.providerLiteral = strings.TrimSpace(v)
				// "default" is Codex's built-in status line, NOT a third-party conflict.
				if !strings.EqualFold(st.providerLiteral, "default") && st.providerLiteral != "" {
					st.providerForeign = true
				}
			case map[string]any:
				srv, _ := v["server"].(string)
				tool, _ := v["tool"].(string)
				st.providerServer = strings.TrimSpace(srv)
				st.providerTool = strings.TrimSpace(tool)
				if st.providerServer == codexMCPServerName && st.providerTool == codexStatuslineTool {
					st.providerOurs = true
				} else if st.providerServer != "" || st.providerTool != "" {
					st.providerForeign = true
				}
			}
		}
	}

	// 3. Inspect mcp_servers["agent-hud"]
	if mcps, ok := doc["mcp_servers"].(map[string]any); ok {
		if ahud, ok := mcps[codexMCPServerName].(map[string]any); ok {
			st.hasMCPServer = true
			st.mcpEnabled = true // Codex defaults enabled=true when omitted
			if cmd, ok := ahud["command"].(string); ok {
				st.mcpCommand = strings.TrimSpace(cmd)
			}
			if rawArgs, ok := ahud["args"].([]any); ok {
				st.mcpArgs = make([]string, 0, len(rawArgs))
				for _, a := range rawArgs {
					if sArg, ok := a.(string); ok {
						st.mcpArgs = append(st.mcpArgs, sArg)
					}
				}
			}
			if en, ok := ahud["enabled"].(bool); ok {
				st.mcpEnabled = en
			}
		}
	}

	// 4. Inspect plugins."agent-hud@..." enabled state
	if plugins, ok := doc["plugins"].(map[string]any); ok {
		for k, v := range plugins {
			if k == codexMCPServerName || strings.HasPrefix(k, codexMCPServerName+"@") {
				if pm, ok := v.(map[string]any); ok {
					if en, ok := pm["enabled"].(bool); ok && en {
						st.hasEnabledPlugin = true
						break
					}
				}
			}
		}
	}

	return st, nil
}

func (s *JSONSettingsStore) inspectCodex() (port.HostWireStatus, error) {
	sp, err := s.codexConfigPath()
	if err != nil {
		return port.HostWireStatus{}, err
	}
	st := port.HostWireStatus{
		Host:         "codex",
		SettingsPath: sp,
		Detected:     s.detectHost(sp, hostBinaries("codex")...),
	}
	// Only a backup of THIS config.toml counts (see backupPath); the legacy per-host file is not
	// reported, as it may belong to another CODEX_HOME.
	if _, bErr := os.Stat(s.codexBackupPath(sp)); bErr == nil {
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

	parsed, err := analyzeCodexTOML(string(raw))
	if err != nil {
		return st, fmt.Errorf("parse %s: %w", sp, err)
	}

	if parsed.mcpCommand != "" {
		st.Command = parsed.mcpCommand + " mcp"
	} else if parsed.hasEnabledPlugin {
		st.Command = "plugin:agent-hud"
	}
	st.ForeignOwner = parsed.providerForeign

	hasWorkingMCP := (parsed.hasMCPServer && parsed.mcpEnabled) || parsed.hasEnabledPlugin
	st.Wired = parsed.providerOurs && parsed.featureEnabled && hasWorkingMCP

	switch {
	case st.Wired:
		st.StatusMessage = "wired"
	case parsed.providerForeign:
		if parsed.providerLiteral != "" {
			st.StatusMessage = fmt.Sprintf("foreign status_line_provider configured (%q)", parsed.providerLiteral)
		} else {
			st.StatusMessage = fmt.Sprintf("foreign status_line_provider configured (%s/%s)", parsed.providerServer, parsed.providerTool)
		}
	case parsed.hasMCPServer && !parsed.mcpEnabled && !hasWorkingMCP:
		st.StatusMessage = "mcp_servers.agent-hud is disabled (enabled = false)"
	case (parsed.providerOurs || hasWorkingMCP) && !parsed.featureEnabled:
		st.StatusMessage = "features.tui_extensions_statusline is disabled"
	case hasWorkingMCP && !parsed.providerOurs:
		st.StatusMessage = "tui.status_line_provider not configured for agent-hud"
	case parsed.providerOurs && !hasWorkingMCP:
		st.StatusMessage = "mcp_servers.agent-hud not configured"
	default:
		st.StatusMessage = "not wired"
	}
	return st, nil
}

func (s *JSONSettingsStore) wireCodex(binaryPath string, opts port.WireOptions) (port.WireResult, error) {
	sp, err := s.codexConfigPath()
	if err != nil {
		return port.WireResult{}, err
	}
	bin := strings.TrimSpace(binaryPath)
	if bin == "" {
		return port.WireResult{}, fmt.Errorf("binary path cannot be empty")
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

	var existing string
	if raw, rErr := os.ReadFile(realTarget); rErr == nil {
		existing = string(raw)
	} else if !errors.Is(rErr, os.ErrNotExist) {
		return port.WireResult{}, rErr
	}

	parsed, err := analyzeCodexTOML(existing)
	if err != nil {
		return port.WireResult{}, fmt.Errorf("parse %s: %w", sp, err)
	}

	if parsed.providerForeign && !opts.Replace {
		return port.WireResult{}, port.ErrForeignStatusLine
	}

	// Compute edited TOML and verify via BurntSushi/toml in memory BEFORE mutating any backup or disk file.
	updated := applyCodexWireEdits(existing, bin)
	verified, vErr := analyzeCodexTOML(updated)
	if vErr != nil {
		return port.WireResult{}, fmt.Errorf("internal error: edited codex config.toml failed validation: %w", vErr)
	}
	if !verified.featureEnabled || !verified.providerOurs || !verified.hasMCPServer || !verified.mcpEnabled || verified.mcpCommand != bin || !slices.Equal(verified.mcpArgs, []string{"mcp"}) {
		return port.WireResult{}, fmt.Errorf("internal error: edited codex config.toml did not satisfy expected state (%+v)", verified)
	}

	replaced := false
	backupPath := ""
	var prevBackupBytes []byte
	hadPrevBackup := false
	if parsed.providerForeign {
		backupPath = s.codexBackupPath(realTarget)
		if oldB, rErr := os.ReadFile(backupPath); rErr == nil {
			prevBackupBytes = oldB
			hadPrevBackup = true
		}
		if err := writeCodexBackup(backupPath, codexProviderBackup{
			Host:         "codex",
			BackedUpAt:   time.Now().UTC().Format(time.RFC3339),
			HadPrevious:  true,
			Server:       parsed.providerServer,
			Tool:         parsed.providerTool,
			Literal:      parsed.providerLiteral,
			SettingsPath: backupTargetKey(realTarget),
		}); err != nil {
			return port.WireResult{}, fmt.Errorf("backup codex status_line_provider: %w", err)
		}
		replaced = true
	}

	if err := writeAtomicWithPerm(realTarget, []byte(updated), perm); err != nil {
		if backupPath != "" {
			if hadPrevBackup {
				_ = writeAtomicWithPerm(backupPath, prevBackupBytes, 0o600)
			} else {
				_ = os.Remove(backupPath)
			}
		}
		return port.WireResult{}, err
	}

	return port.WireResult{
		Host:         "codex",
		SettingsPath: sp,
		Command:      bin + " mcp",
		BackupPath:   backupPath,
		Replaced:     replaced,
	}, nil
}

func (s *JSONSettingsStore) unwireCodex() (port.UnwireResult, error) {
	sp, err := s.codexConfigPath()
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
			return port.UnwireResult{Host: "codex", SettingsPath: sp}, nil
		}
		return port.UnwireResult{}, err
	}
	existing := string(raw)

	parsed, err := analyzeCodexTOML(existing)
	if err != nil {
		return port.UnwireResult{}, fmt.Errorf("parse %s: %w", sp, err)
	}

	// Ownership guard MUST execute before restoring any backup or deleting entries.
	if parsed.providerForeign {
		return port.UnwireResult{}, port.ErrForeignStatusLine
	}

	var restoreVal string
	var restoredCmd string
	restoredBackup := false
	// The record is keyed by the config file (see codexBackupPath); a record of another CODEX_HOME
	// sits under another name and is never read here. A record of an earlier build, kept under the
	// per-host name, is still honored when no record for this file exists — but only on the one
	// witness such a record allows: the file still carries agent-hud's own provider entry, which is
	// what a wire of THIS file put there. A file that got the entry from another config directory,
	// wired by that build, would otherwise have that directory's provider restored into it and the
	// only record consumed (the same witness statusLineStillWiresAgentHUD holds claude/agy to).
	bp := s.codexBackupPath(realTarget)
	bRaw, bErr := os.ReadFile(bp)
	if bErr != nil {
		legacy := s.legacyBackupPath("codex")
		if lRaw, lErr := os.ReadFile(legacy); lErr == nil {
			bRaw, bp = lRaw, legacy
		}
	}
	if bRaw != nil {
		var b codexProviderBackup
		if json.Unmarshal(bRaw, &b) == nil && b.HadPrevious && (b.SettingsPath == "" || b.SettingsPath == backupTargetKey(realTarget)) {
			// A record that names no target (an earlier build) may belong to another config
			// directory; it counts as this file's only while the file still wires agent-hud. A
			// record that names this target (the check above) needs no witness.
			if (b.SettingsPath != "" || parsed.providerOurs) && (b.Server != "" || b.Tool != "" || b.Literal != "") {
				if b.Server != "" || b.Tool != "" {
					restoreVal = fmt.Sprintf("{ server = %s, tool = %s }", tomlQuote(b.Server), tomlQuote(b.Tool))
					restoredCmd = b.Server + "/" + b.Tool
				} else {
					restoreVal = tomlQuote(b.Literal)
					restoredCmd = b.Literal
				}
				restoredBackup = true
			}
		}
	}

	// Only remove [mcp_servers.agent-hud] when its command explicitly belongs to agent-hud
	// (never delete a remote HTTP/SSE server entry that has no command field).
	removeMCP := parsed.hasMCPServer && parsed.mcpCommand != "" && isAgentHUDCommand(parsed.mcpCommand)
	updated := applyCodexUnwireEdits(existing, restoreVal, removeMCP)

	if _, vErr := analyzeCodexTOML(updated); vErr != nil {
		return port.UnwireResult{}, fmt.Errorf("internal error: unwired codex config.toml failed validation: %w", vErr)
	}

	if err := writeAtomicWithPerm(realTarget, []byte(updated), perm); err != nil {
		return port.UnwireResult{}, err
	}
	if restoredBackup {
		_ = os.Remove(bp)
	}

	return port.UnwireResult{
		Host:            "codex",
		SettingsPath:    sp,
		RestoredBackup:  restoredBackup,
		RestoredCommand: restoredCmd,
	}, nil
}

func writeCodexBackup(path string, b codexProviderBackup) error {
	encoded, err := json.MarshalIndent(b, "", "  ")
	if err != nil {
		return err
	}
	encoded = append(encoded, '\n')
	return writeAtomicWithPerm(path, encoded, 0o600)
}

// ── Lexical-aware surgical TOML editor (100% comment/formatting/multiline-string/BOM preserving) ──

type tomlSection struct {
	path      []string
	isArray   bool
	startLine int
	endLine   int // inclusive
}

type tomlAssignment struct {
	fullPath  []string
	section   []string
	startLine int
	endLine   int // inclusive
	// inArrayTable reports whether the assignment lives inside an array-of-tables element, i.e.
	// its section header is `[[x]]` or is nested under one (`[[ui]]` + `[ui.status_line]`).
	// Such an assignment is NOT the plain `[x] key = ...` setting even though fullPath is
	// identical: the key belongs to ONE element of an array, so editors that address settings by
	// path (deleteKeyExact, deleteInlineTableKeys) must skip it. Skipping it also protects a
	// user's line from being deleted when a caller mistook an array section for "not configured".
	inArrayTable bool
}

type tomlLayout struct {
	hasBOM bool
	// lines holds the document line by line and eols the line break that ended each of them in
	// the document: "\n", "\r\n", or "" behind a last line that has none. An edit changes the
	// lines it is about and every other line goes back the way it came, its own line break
	// included.
	lines       []string
	eols        []string
	eol         string // the line ending of the document, for lines the editor writes
	sections    []tomlSection
	assignments []tomlAssignment
}

func applyCodexWireEdits(src, binPath string) string {
	doc := parseTomlLayout(src)

	// 1. Set features.tui_extensions_statusline = true.
	doc.setKey([]string{"features"}, codexFeatureFlag, "true")

	// 2. Replace any existing tui.status_line_provider subtable/dotted keys and set inline table.
	doc.deleteSubtable([]string{"tui", "status_line_provider"})
	doc.deleteAssignmentsWithPrefix([]string{"tui", "status_line_provider"})
	provVal := fmt.Sprintf("{ server = %s, tool = %s }", tomlQuote(codexMCPServerName), tomlQuote(codexStatuslineTool))
	doc.setKey([]string{"tui"}, "status_line_provider", provVal)

	// 3. Upsert [mcp_servers.agent-hud] (handling quoted [mcp_servers."agent-hud"] and removing dotted conflicts).
	mcpPath := []string{"mcp_servers", codexMCPServerName}
	doc.deleteAssignmentsOutsideSection(mcpPath)
	doc.setKey(mcpPath, "command", tomlQuote(binPath))
	doc.setKey(mcpPath, "args", `["mcp"]`)
	// Remove explicit enabled = false so Codex loads the server.
	doc.deleteKeyExact([]string{"mcp_servers", codexMCPServerName, "enabled"})

	return doc.render()
}

func applyCodexUnwireEdits(src, restoreProviderVal string, removeMCP bool) string {
	doc := parseTomlLayout(src)

	doc.deleteSubtable([]string{"tui", "status_line_provider"})
	doc.deleteAssignmentsWithPrefix([]string{"tui", "status_line_provider"})
	if restoreProviderVal != "" {
		doc.setKey([]string{"tui"}, "status_line_provider", restoreProviderVal)
	}

	if removeMCP {
		mcpPath := []string{"mcp_servers", codexMCPServerName}
		doc.deleteSubtable(mcpPath)
		doc.deleteAssignmentsWithPrefix(mcpPath)
	}

	return doc.render()
}

// A document that was only read is given back byte for byte by render: the blank lines that open
// and close it, a last line without a line break, and a line break of either kind after any
// line. (It used to lose the blank lines at both ends and end in exactly one line ending.)
func parseTomlLayout(src string) *tomlLayout {
	hasBOM := strings.HasPrefix(src, utf8BOM)
	if hasBOM {
		src = strings.TrimPrefix(src, utf8BOM)
	}
	eol := "\n"
	if strings.Contains(src, "\r\n") {
		eol = "\r\n"
	}
	var lines, eols []string
	for len(src) > 0 {
		line, term := src, ""
		if i := strings.IndexByte(src, '\n'); i >= 0 {
			line, term = src[:i], "\n"
			if strings.HasSuffix(line, "\r") {
				line = strings.TrimSuffix(line, "\r")
				term = "\r\n"
			}
			src = src[i+1:]
		} else {
			src = ""
		}
		lines = append(lines, line)
		eols = append(eols, term)
	}
	doc := &tomlLayout{hasBOM: hasBOM, lines: lines, eols: eols, eol: eol}
	doc.rescan()
	return doc
}

func (d *tomlLayout) rescan() {
	d.sections = nil
	d.assignments = nil

	var curSection []string
	curSectionIdx := -1
	inBasicML := false
	inLitML := false
	bracketDepth := 0
	pendingAssignIdx := -1

	for i, line := range d.lines {
		atTopLevel := !inBasicML && !inLitML && bracketDepth == 0

		if atTopLevel && pendingAssignIdx < 0 {
			trimmed := strings.TrimSpace(line)
			if trimmed == "" || strings.HasPrefix(trimmed, "#") {
				// Comments / blank lines stay attached to surrounding context.
			} else if path, isArray, ok := parseTableHeader(trimmed); ok {
				if curSectionIdx >= 0 {
					d.sections[curSectionIdx].endLine = i - 1
				}
				d.sections = append(d.sections, tomlSection{
					path:      path,
					isArray:   isArray,
					startLine: i,
					endLine:   len(d.lines) - 1,
				})
				curSectionIdx = len(d.sections) - 1
				curSection = path
			} else if keys, eqIdx, ok := parseAssignmentLHS(line); ok {
				full := make([]string, 0, len(curSection)+len(keys))
				full = append(full, curSection...)
				full = append(full, keys...)
				d.assignments = append(d.assignments, tomlAssignment{
					fullPath:     full,
					section:      append([]string(nil), curSection...),
					startLine:    i,
					endLine:      i,
					inArrayTable: d.sectionIsArrayNested(curSection),
				})
				pendingAssignIdx = len(d.assignments) - 1
				inBasicML, inLitML, bracketDepth = scanTomlLexState(line[eqIdx+1:], inBasicML, inLitML, bracketDepth)
				if !inBasicML && !inLitML && bracketDepth == 0 {
					pendingAssignIdx = -1
				}
				continue
			}
		}

		if pendingAssignIdx >= 0 {
			d.assignments[pendingAssignIdx].endLine = i
		}
		inBasicML, inLitML, bracketDepth = scanTomlLexState(line, inBasicML, inLitML, bracketDepth)
		if pendingAssignIdx >= 0 && !inBasicML && !inLitML && bracketDepth == 0 {
			pendingAssignIdx = -1
		}
	}

	if curSectionIdx >= 0 {
		d.sections[curSectionIdx].endLine = len(d.lines) - 1
	}
}

// sectionIsArrayNested reports whether assignments under section path belong to an array of
// tables: either the section's own header is `[[path]]`, or an ancestor header `[[prefix]]` is
// (TOML then makes every table under it an element of that array, e.g. `[[ui]]` + `[ui.status_line]`
// decodes ui as an array). The top-level (empty) section is never an array.
func (d *tomlLayout) sectionIsArrayNested(path []string) bool {
	if len(path) == 0 {
		return false
	}
	for _, sec := range d.sections {
		if sec.isArray && hasPathPrefix(path, sec.path) {
			return true
		}
	}
	return false
}

// sectionBodyEnd returns the last line belonging to sections[secIdx] itself,
// backing up past trailing blank lines and any contiguous comment block directly
// preceding the next section header so next-section comments are never lost or split.
func (d *tomlLayout) sectionBodyEnd(secIdx int) int {
	sec := d.sections[secIdx]
	end := sec.endLine
	for end > sec.startLine && strings.TrimSpace(d.lines[end]) == "" {
		end--
	}
	hasNextSection := secIdx+1 < len(d.sections)
	if hasNextSection {
		// Back up over any contiguous comment block directly attached to the next section header.
		commentStart := end
		for commentStart > sec.startLine && strings.HasPrefix(strings.TrimSpace(d.lines[commentStart]), "#") {
			commentStart--
		}
		if commentStart < end {
			end = commentStart
			for end > sec.startLine && strings.TrimSpace(d.lines[end]) == "" {
				end--
			}
		}
	}
	return end
}

func (d *tomlLayout) deleteLineRange(start, end int) {
	if start < 0 || end < start || start >= len(d.lines) {
		return
	}
	if end >= len(d.lines) {
		end = len(d.lines) - 1
	}
	copy(d.lines[start:], d.lines[end+1:])
	d.lines = d.lines[:len(d.lines)-(end-start+1)]
	copy(d.eols[start:], d.eols[end+1:])
	d.eols = d.eols[:len(d.eols)-(end-start+1)]
	d.rescan()
}

// replaceLines puts one line in the place of lines [start, end]. It ends the way the last of
// those did: a value spread over several lines collapses onto its first line, and a last line
// without a line break stays the document's last.
func (d *tomlLayout) replaceLines(start, end int, line string) {
	term := d.eols[end]
	copy(d.lines[start+1:], d.lines[end+1:])
	d.lines[start] = line
	d.lines = d.lines[:len(d.lines)-(end-start)]
	copy(d.eols[start+1:], d.eols[end+1:])
	d.eols[start] = term
	d.eols = d.eols[:len(d.eols)-(end-start)]
}

// insertLines puts newLines behind line after (-1: in front of the first line). The new lines
// end the way the line behind them does. When that line was the document's last and had no line
// break, it is closed with the document's line ending and the new last line takes its place, so
// that appending never adds a line break the document did not have.
func (d *tomlLayout) insertLines(after int, newLines []string) {
	term := d.eol
	if after >= 0 {
		term = d.eols[after]
		if term == "" {
			d.eols[after] = d.eol
		}
	}
	terms := make([]string, len(newLines))
	for i := range terms {
		terms[i] = term
		if term == "" && i < len(terms)-1 {
			terms[i] = d.eol
		}
	}
	at := after + 1
	d.lines = append(d.lines, newLines...)
	copy(d.lines[at+len(newLines):], d.lines[at:len(d.lines)-len(newLines)])
	copy(d.lines[at:], newLines)
	d.eols = append(d.eols, terms...)
	copy(d.eols[at+len(terms):], d.eols[at:len(d.eols)-len(terms)])
	copy(d.eols[at:], terms)
}

// deleteSubtable removes targetPath AND all nested subtables under targetPath
// (e.g. [mcp_servers.agent-hud] and [mcp_servers.agent-hud.env]) while preserving
// any header comments belonging to subsequent unrelated sections.
func (d *tomlLayout) deleteSubtable(targetPath []string) {
	for {
		found := -1
		for idx, sec := range d.sections {
			if !sec.isArray && hasPathPrefix(sec.path, targetPath) {
				found = idx
				break
			}
		}
		if found < 0 {
			return
		}
		sec := d.sections[found]
		start := sec.startLine
		end := d.sectionBodyEnd(found)
		if d.blankSeparatorBefore(start) {
			start--
		}
		d.deleteLineRange(start, end)
	}
}

// blankSeparatorBefore reports whether the blank line in front of the header at line start goes
// with it: the one blank line that separated the header from what precedes it, as setKey writes
// before a section it appends. setKey writes that line behind a last line of the document that
// was not blank, so a blank line that opens the file was the user's and stays, as does a run of
// several blank lines.
func (d *tomlLayout) blankSeparatorBefore(start int) bool {
	if start <= 1 || strings.TrimSpace(d.lines[start-1]) != "" {
		return false
	}
	return strings.TrimSpace(d.lines[start-2]) != ""
}

func (d *tomlLayout) deleteAssignmentsWithPrefix(prefix []string) {
	for {
		found := -1
		for idx, a := range d.assignments {
			if hasPathPrefix(a.fullPath, prefix) {
				found = idx
				break
			}
		}
		if found < 0 {
			return
		}
		a := d.assignments[found]
		d.deleteLineRange(a.startLine, a.endLine)
	}
}

func (d *tomlLayout) deleteAssignmentsOutsideSection(secPath []string) {
	for {
		found := -1
		for idx, a := range d.assignments {
			if hasPathPrefix(a.fullPath, secPath) && !equalPath(a.section, secPath) {
				found = idx
				break
			}
		}
		if found < 0 {
			return
		}
		a := d.assignments[found]
		d.deleteLineRange(a.startLine, a.endLine)
	}
}

// deleteKeyExact removes assignments whose full key path equals fullPath. Assignments inside an
// array-of-tables element are skipped: their key belongs to one array element, not to the plain
// `[section] key` setting, so deleting by path would destroy a line the caller does not own.
func (d *tomlLayout) deleteKeyExact(fullPath []string) {
	for {
		found := -1
		for idx, a := range d.assignments {
			if !a.inArrayTable && equalPath(a.fullPath, fullPath) {
				found = idx
				break
			}
		}
		if found < 0 {
			return
		}
		a := d.assignments[found]
		d.deleteLineRange(a.startLine, a.endLine)
	}
}

// trailingTomlComment returns the comment at the end of the line of a single-line
// assignment, including the whitespace before it ("  # note"), or "" when the
// line has none. It is lexically aware: a '#' inside a basic/literal string, or
// inside an inline table or array, is not a comment. When the line cannot be
// lexed confidently it returns "" rather than guessing.
//
// It must not be handed the last line of a value spread over several lines:
// that line is the tail of the value (a string's last words, an array's last
// element), which only the lines before it can tell from a line of its own.
// Callers that hold the whole assignment use trailingCommentOf.
func trailingTomlComment(line string) string {
	// Leading whitespace is not the user's separator: drop it. The whitespace
	// between the value and the '#' is, and stays.
	line = strings.TrimLeft(line, " \t")
	// "key = value ...": skip the key and '=' so that a '#' in a quoted key
	// cannot be mistaken for a comment either. skipTomlValue stops at the
	// whitespace that follows the value, which is then preserved before the '#'.
	i := 0
	if keys, eq, ok := parseAssignmentLHS(line); ok && len(keys) > 0 {
		i = eq + 1
		for i < len(line) && (line[i] == ' ' || line[i] == '\t') {
			i++
		}
	}
	if i >= len(line) {
		return ""
	}
	end := skipTomlValue(line, i)
	if end < 0 {
		return ""
	}
	return tomlCommentAfter(line, end)
}

// trailingCommentOf returns the comment at the end of assignment a's last line,
// including the whitespace before it, or "" when the line has none.
//
// A value spread over several lines ends in the middle of its last line: a
// multi-line string closes behind its last words, an array or inline table
// behind its last element. That line cannot be lexed on its own, so the lexer
// is replayed from the '=' to where the last line begins (the walk by which
// rescan told the assignment's lines apart) and the value is followed from
// there to where it closes. Reading the tail as a line of its own dropped the
// comment, or worse, took text of the string for one and wrote it as a comment
// behind the new value.
func (d *tomlLayout) trailingCommentOf(a tomlAssignment) string {
	if a.startLine == a.endLine {
		return trailingTomlComment(d.lines[a.endLine])
	}
	end := d.valueEndOnLine(a)
	if end < 0 {
		return ""
	}
	return tomlCommentAfter(d.lines[a.endLine], end)
}

// tomlCommentAfter returns the comment that follows a value ending just before
// line[end], with the whitespace between the two, or "" when the line ends
// there or goes on with something else.
func tomlCommentAfter(line string, end int) string {
	j := end
	for j < len(line) && (line[j] == ' ' || line[j] == '\t') {
		j++
	}
	if j >= len(line) || line[j] != '#' {
		return ""
	}
	return line[end:]
}

// valueEndOnLine returns the index just past the value of assignment a on its last line, or -1
// when the lexer does not find it there.
func (d *tomlLayout) valueEndOnLine(a tomlAssignment) int {
	_, eq, ok := parseAssignmentLHS(d.lines[a.startLine])
	if !ok {
		return -1
	}
	// The same walk rescan makes from the '=' to the line before the last one.
	inBasicML, inLitML, bracketDepth := scanTomlLexState(d.lines[a.startLine][eq+1:], false, false, 0)
	for i := a.startLine + 1; i < a.endLine; i++ {
		inBasicML, inLitML, bracketDepth = scanTomlLexState(d.lines[i], inBasicML, inLitML, bracketDepth)
	}
	if !inBasicML && !inLitML && bracketDepth == 0 {
		return -1
	}
	closedAt, _, _, _ := scanTomlLex(d.lines[a.endLine], inBasicML, inLitML, bracketDepth)
	return closedAt
}

// skipTomlValue returns the index just past the TOML value starting at s[i], or
// -1 when it is not a value that can appear on a single line (multi-line
// strings that do not close on this line, unterminated strings/brackets,
// mismatched brackets, or a value that runs into a comment).
func skipTomlValue(s string, i int) int {
	if i >= len(s) {
		return -1
	}
	switch s[i] {
	case '"', '\'':
		return skipTomlString(s, i)
	case '{', '[':
		want := byte('}')
		if s[i] == '[' {
			want = ']'
		}
		for j := i + 1; j < len(s); j++ {
			switch s[j] {
			case '"', '\'':
				next := skipTomlValue(s, j)
				if next < 0 {
					return -1
				}
				j = next - 1
			case '#':
				return -1
			case '{', '[':
				next := skipTomlValue(s, j)
				if next < 0 {
					return -1
				}
				j = next - 1
			case '}', ']':
				if s[j] != want {
					return -1
				}
				return j + 1
			}
		}
		return -1
	default:
		j := i
		for j < len(s) && strings.IndexByte(",}]# \t", s[j]) < 0 {
			j++
		}
		return j
	}
}

// skipTomlString returns the index just past the TOML string starting at s[i]
// (a basic, literal, or multi-line string), or -1 when it does not close on
// this line. A multi-line string whose opening and closing delimiters share a
// line (`”'ok”'`, `"""ok"""`) is a legal single-line value and is accepted.
func skipTomlString(s string, i int) int {
	q := s[i]
	if strings.HasPrefix(s[i:], strings.Repeat(string(q), 3)) {
		return skipTomlDelimited(s, i+3, strings.Repeat(string(q), 3), q == '"')
	}
	return skipTomlDelimited(s, i+1, string(q), q == '"')
}

// skipTomlDelimited returns the index just past the first unescaped occurrence
// of close at or after s[from], honoring backslash escapes when escaped is
// true. TOML allows up to two extra closing quotes to belong to a multi-line
// string body, so a longer run of the delimiter character is consumed whole.
func skipTomlDelimited(s string, from int, close string, escaped bool) int {
	for j := from; j < len(s); {
		if escaped && s[j] == '\\' {
			j += 2
			continue
		}
		if strings.HasPrefix(s[j:], close) {
			k := j + len(close)
			for k < len(s) && s[k] == close[0] {
				k++
			}
			return k
		}
		j++
	}
	return -1
}

func (d *tomlLayout) setKey(secPath []string, key, valueExpr string) {
	fullPath := make([]string, 0, len(secPath)+1)
	fullPath = append(fullPath, secPath...)
	fullPath = append(fullPath, key)

	// 1. If an assignment for this exact fullPath already exists, replace it in place. The line
	// keeps everything up to the value — its indentation, the key as written, the '=' and the
	// space behind it — and the comment at its end: the value is what changes, not the line.
	// (Ported from the fix/hardening-and-review-findings branch, helpers verbatim.)
	for _, a := range d.assignments {
		if equalPath(a.fullPath, fullPath) {
			d.replaceLines(a.startLine, a.endLine, lineWithValue(d.lines[a.startLine], valueExpr)+d.trailingCommentOf(a))
			d.rescan()
			return
		}
	}

	// 2. If secPath itself was defined as an inline table assignment (e.g. features = { shell_tool = true }),
	//    update inside that inline table to avoid TOML 1.0 table redefinition errors.
	for _, a := range d.assignments {
		if equalPath(a.fullPath, secPath) && a.startLine == a.endLine {
			if updatedLine, ok := upsertInlineTableKey(d.lines[a.startLine], key, valueExpr); ok {
				d.lines[a.startLine] = updatedLine
				d.rescan()
				return
			}
		}
	}

	// 3. If the explicit target section header [secPath] already exists, insert right after its body
	//    (before any comment block attached to the next section header).
	for idx, sec := range d.sections {
		if !sec.isArray && equalPath(sec.path, secPath) {
			d.insertLines(d.sectionBodyEnd(idx), []string{formatTomlKey(key) + " = " + valueExpr})
			d.rescan()
			return
		}
	}

	// 4. If sibling dotted-key assignments already implicitly created secPath
	//    (e.g. features.unified_exec = true or tui.notifications = true),
	//    append another dotted-key line in the same section instead of illegally redefining [secPath].
	//
	//    Only assignments whose section is a STRICT prefix of secPath qualify: such a dotted key
	//    (features.unified_exec under the root table) is what created secPath implicitly. An
	//    assignment inside a SUBTABLE of secPath ([status_line.extra] -> status_line.extra.foo) has
	//    secPath as the prefix of its full path too, but emitting our key next to it would format the
	//    LHS relative to that subtable and silently file the key under [status_line.extra] instead of
	//    [status_line]. That produced valid TOML without the expected key, so callers aborted with an
	//    "internal error" and could never wire such a file. Subtable assignments must fall through to
	//    step 5, where a fresh [secPath] header is added.
	lastSiblingIdx := -1
	for idx, a := range d.assignments {
		if hasPathPrefix(a.fullPath, secPath) && isStrictPathPrefix(a.section, secPath) {
			lastSiblingIdx = idx
		}
	}
	if lastSiblingIdx >= 0 {
		a := d.assignments[lastSiblingIdx]
		lhs := formatKeyRelative(a.section, fullPath)
		d.insertLines(a.endLine, []string{lhs + " = " + valueExpr})
		d.rescan()
		return
	}

	// 5. Append a new section at EOF.
	//
	//    Reaching this point with a subtable of secPath present ([status_line.extra] but no
	//    [status_line] header) is legitimate: TOML allows a parent table header to follow its
	//    children. Appending at EOF is always a safe position because a table header line closes
	//    whichever table (or subtable) preceded it, so the new key can never be swallowed by the
	//    last subtable's body — it lands in [secPath] itself.
	//
	//    One blank line separates the section from what precedes it, unless the document already
	//    ends with blank lines: those are kept as they are, and unwire leaves them there.
	var newLines []string
	if len(d.lines) > 0 && strings.TrimSpace(d.lines[len(d.lines)-1]) != "" {
		newLines = append(newLines, "")
	}
	newLines = append(newLines, "["+formatTomlPath(secPath)+"]", formatTomlKey(key)+" = "+valueExpr)
	d.insertLines(len(d.lines)-1, newLines)
	d.rescan()
}

// lineWithValue returns line with its value replaced by valueExpr. Everything in front of the
// value stays as written: the indentation, the key with its quoting, the '=' and the whitespace
// behind it. The line must be an assignment.
func lineWithValue(line, valueExpr string) string {
	_, eq, ok := parseAssignmentLHS(line)
	if !ok {
		return valueExpr
	}
	v := eq + 1
	for v < len(line) && (line[v] == ' ' || line[v] == '\t') {
		v++
	}
	return line[:v] + valueExpr
}

// inlineTableBounds returns the positions in line of the braces of the inline table assigned
// there, its '{' and the '}' that closes it; ok is false when the line does not assign an inline
// table that closes on the line. The braces are found with the TOML value lexer, so a brace
// inside a string of the table or inside the comment at the end of the line
// (`status_line = { … } # see {x}`) is not taken for the table's own: looking for the last '}' of
// the line took the comment's, and the comment ended up inside the table and the table inside the
// comment.
func inlineTableBounds(line string) (openIdx, closeIdx int, ok bool) {
	_, eq, ok := parseAssignmentLHS(line)
	if !ok {
		return 0, 0, false
	}
	i := eq + 1
	for i < len(line) && (line[i] == ' ' || line[i] == '\t') {
		i++
	}
	if i >= len(line) || line[i] != '{' {
		return 0, 0, false
	}
	end := skipTomlValue(line, i)
	if end < 0 {
		return 0, 0, false
	}
	return i, end - 1, true
}

// inlineEntry is one top-level entry of the body of an inline table: the bytes [start, end) of
// the body, without the whitespace and the commas around it.
type inlineEntry struct {
	start, end int
}

// inlineTableEntries returns the top-level entries of body, the text between the braces of an
// inline table, and whether the body could be read at all. The entries are cut at the commas
// outside strings and outside nested tables and arrays; a comment, should one follow, ends them
// too. The strings are followed with the TOML lexer rather than by counting quote characters: a
// string written with three quotation marks holding one more of them (`"""a"b"""`), or a
// literal string written with three apostrophes around a value holding an apostrophe of its own,
// has an odd number of those, and counting took everything behind it up to the next comma for
// part of the string, so the entry swallowed its neighbor. ok is false when a string or a
// bracket does not close; nothing is edited then.
func inlineTableEntries(body string) (entries []inlineEntry, ok bool) {
	i := 0
	for i < len(body) {
		for i < len(body) && isInlineTableSpace(body[i]) {
			i++
		}
		if i >= len(body) || body[i] == '#' {
			break
		}
		end, next, ok := inlineEntryEnd(body, i)
		if !ok {
			return nil, false
		}
		if end > i {
			entries = append(entries, inlineEntry{i, end})
		}
		i = next
	}
	return entries, true
}

// inlineEntryEnd returns where the entry that starts at body[start] ends — just past its last
// character — and the index just past the comma behind it (len(body) when there is none).
func inlineEntryEnd(body string, start int) (end, next int, ok bool) {
	i := start
	for i < len(body) {
		switch body[i] {
		case '"', '\'':
			n := skipTomlString(body, i)
			if n < 0 {
				return 0, 0, false
			}
			i = n
		case '{', '[':
			n := skipTomlValue(body, i)
			if n < 0 {
				return 0, 0, false
			}
			i = n
		case ',', '#', '\r', '\n':
			return trimmedEntryEnd(body, start, i), commaEnd(body, i), true
		default:
			i++
		}
	}
	return trimmedEntryEnd(body, start, i), i, true
}

func trimmedEntryEnd(body string, start, end int) int {
	for end > start && isInlineTableSpace(body[end-1]) {
		end--
	}
	return end
}

func commaEnd(body string, i int) int {
	if body[i] == ',' {
		return i + 1
	}
	return i
}

func isInlineTableSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\r' || c == '\n'
}

// splitInlineTableEntries splits the body of an inline table on top-level commas into the text of
// each entry (nil when the body cannot be read).
func splitInlineTableEntries(body string) []string {
	entries, ok := inlineTableEntries(body)
	if !ok {
		return nil
	}
	parts := make([]string, len(entries))
	for i, e := range entries {
		parts[i] = body[e.start:e.end]
	}
	return parts
}

// inlineEntryKey returns the key of the entry text, a plain assignment, or "" when it has none.
func inlineEntryKey(text string) string {
	k, _, ok := parseAssignmentLHS(text)
	if !ok || len(k) != 1 {
		return ""
	}
	return k[0]
}

// upsertInlineTableKey sets key=valueExpr inside a single-line TOML inline table assignment. An
// entry for the key already there has only its value replaced: the key as written, the spacing
// around it and everything else on the line — the other entries, their spacing, a trailing comma
// (TOML 1.1), the comment behind the table — stay as they are. A new entry is appended behind the
// last one, in front of a trailing comma, so that removing it again gives the body the user wrote.
func upsertInlineTableKey(line, key, valueExpr string) (string, bool) {
	openIdx, closeIdx, ok := inlineTableBounds(line)
	if !ok {
		return "", false
	}
	body := line[openIdx+1 : closeIdx]
	entries, ok := inlineTableEntries(body)
	if !ok {
		return "", false
	}
	for _, e := range entries {
		text := body[e.start:e.end]
		if inlineEntryKey(text) != key {
			continue
		}
		body = body[:e.start] + lineWithValue(text, valueExpr) + body[e.end:]
		return line[:openIdx+1] + body + line[closeIdx:], true
	}
	entry := formatTomlKey(key) + " = " + valueExpr
	if len(entries) == 0 {
		return line[:openIdx+1] + " " + entry + " " + line[closeIdx:], true
	}
	last := entries[len(entries)-1]
	p := last.end
	for p < len(body) && (body[p] == ' ' || body[p] == '\t') {
		p++
	}
	if p < len(body) && body[p] == ',' {
		// Behind a trailing comma the entry takes the place of the whitespace in front of the
		// closing brace, and the comma stays the last one. Writing `, entry` behind it produced
		// `a = 1, , b = 2`.
		return line[:openIdx+1] + body[:last.end] + ", " + entry + body[p:] + line[closeIdx:], true
	}
	return line[:openIdx+1] + body[:last.end] + ", " + entry + body[last.end:] + line[closeIdx:], true
}

// removeInlineTableKeys takes the entries for keys out of the single-line inline table assigned
// on line. changed says whether one was there, and empty whether the table is left without an
// entry. Such a table — agent-hud's command was all it held, as in
// `status_line = { command = "agent-hud render --host kimi" }` — goes with the entry, its line
// included, so that unwire leaves no empty table behind whose command the host would look for in
// vain.
func removeInlineTableKeys(line string, keys []string) (newLine string, changed, empty bool) {
	openIdx, closeIdx, ok := inlineTableBounds(line)
	if !ok {
		return "", false, false
	}
	body := line[openIdx+1 : closeIdx]
	entries, ok := inlineTableEntries(body)
	if !ok {
		return "", false, false
	}
	var kept []int
	for i, e := range entries {
		if containsString(keys, inlineEntryKey(body[e.start:e.end])) {
			changed = true
			continue
		}
		kept = append(kept, i)
	}
	if !changed {
		return "", false, false
	}
	if len(kept) == 0 {
		return "", true, true
	}
	return line[:openIdx+1] + joinInlineEntries(body, entries, kept) + line[closeIdx:], true, false
}

// joinInlineEntries spells the entries kept of body again as the body of an inline table, the way
// they were written: the whitespace that opens the body, the gap between two kept entries that
// were neighbors, and behind the last one what was written behind it when it was the last entry.
// Where entries were taken out, one comma takes their place with the whitespace that followed the
// earlier entry's comma, and behind the last kept entry a trailing comma is written only when the
// body ended with one. An inline table in a TOML 1.0 document never gains a trailing comma, and
// one that had it (TOML 1.1) keeps it.
func joinInlineEntries(body string, entries []inlineEntry, kept []int) string {
	out := body[:len(body)-len(strings.TrimLeft(body, " \t"))]
	out += body[entries[kept[0]].start:entries[kept[0]].end]
	for j := 1; j < len(kept); j++ {
		prev, cur := kept[j-1], kept[j]
		switch cur {
		case prev + 1:
			out += body[entries[prev].end:entries[cur].start]
		default:
			p := entries[prev].end
			for p < len(body) && isInlineTableSpace(body[p]) {
				p++
			}
			if p < len(body) && body[p] == ',' {
				p++
			}
			q := p
			for q < len(body) && isInlineTableSpace(body[q]) {
				q++
			}
			out += "," + body[p:q]
		}
		out += body[entries[cur].start:entries[cur].end]
	}
	last := kept[len(kept)-1]
	if last == len(entries)-1 {
		return out + body[entries[last].end:]
	}
	// The entries behind the last kept one are gone, and with them the comma that joined the
	// last kept entry to the first of them. What closed the body closes it now: a trailing
	// comma with the whitespace behind it, or just the whitespace in front of the brace.
	tail := body[entries[len(entries)-1].end:]
	if p := len(tail) - len(strings.TrimLeft(tail, " \t")); p < len(tail) && tail[p] == ',' {
		out += ","
	}
	return out + tail[len(strings.TrimRight(tail, " \t")):]
}

// deleteInlineTableKeys removes the given keys from the single-line inline table assigned to
// fullPath (e.g. `status_line = { command = "..." }`). It reports whether anything changed and
// whether the inline table became empty, in which case the whole assignment goes with the entry.
// Assignments inside an array-of-tables element are skipped for the same reason as deleteKeyExact.
func (d *tomlLayout) deleteInlineTableKeys(fullPath, keys []string) (changed bool, empty bool) {
	for _, a := range d.assignments {
		if a.inArrayTable || !equalPath(a.fullPath, fullPath) || a.startLine != a.endLine {
			continue
		}
		newLine, changed, empty := removeInlineTableKeys(d.lines[a.startLine], keys)
		if !changed {
			return false, false
		}
		if empty {
			// The whole assignment goes with the entry it held — its line, the comment at the end
			// of the line included, and the lines of a comment block below it.
			d.deleteLineRange(a.startLine, a.endLine)
			return true, true
		}
		d.lines[a.startLine] = newLine
		d.rescan()
		return true, false
	}
	return false, false
}

func containsString(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// render gives the document back: every line with the line break that ended it, the UTF-8 BOM in
// front when the document had one, and nothing added or dropped at either end.
func (d *tomlLayout) render() string {
	var b strings.Builder
	if d.hasBOM {
		b.WriteString(utf8BOM)
	}
	for i, line := range d.lines {
		b.WriteString(line)
		if i < len(d.eols) {
			b.WriteString(d.eols[i])
		}
	}
	return b.String()
}

func formatKeyRelative(section, fullPath []string) string {
	rel := fullPath
	if len(section) > 0 && hasPathPrefix(fullPath, section) {
		rel = fullPath[len(section):]
	}
	return formatTomlPath(rel)
}

func formatTomlPath(parts []string) string {
	formatted := make([]string, len(parts))
	for i, p := range parts {
		formatted[i] = formatTomlKey(p)
	}
	return strings.Join(formatted, ".")
}

func formatTomlKey(k string) string {
	if isBareTomlKey(k) {
		return k
	}
	return tomlQuote(k)
}

func isBareTomlKey(k string) bool {
	if k == "" {
		return false
	}
	for i := 0; i < len(k); i++ {
		c := k[i]
		if (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') && (c < '0' || c > '9') && c != '_' && c != '-' {
			return false
		}
	}
	return true
}

// tomlQuote formats a TOML v1.0.0 basic string using only TOML-valid escape sequences (\u00XX for controls).
func tomlQuote(s string) string {
	var b strings.Builder
	b.Grow(len(s) + 2)
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		case '\b':
			b.WriteString(`\b`)
		case '\t':
			b.WriteString(`\t`)
		case '\n':
			b.WriteString(`\n`)
		case '\f':
			b.WriteString(`\f`)
		case '\r':
			b.WriteString(`\r`)
		default:
			if r < 0x20 || r == 0x7f {
				fmt.Fprintf(&b, `\u%04X`, r)
			} else {
				b.WriteRune(r)
			}
		}
	}
	b.WriteByte('"')
	return b.String()
}

// parseTomlBasicString unquotes a TOML v1.0.0 basic string (including \b, \uXXXX, \UXXXXXXXX).
func parseTomlBasicString(quoted string) (string, bool) {
	if len(quoted) < 2 || quoted[0] != '"' || quoted[len(quoted)-1] != '"' {
		return "", false
	}
	inner := quoted[1 : len(quoted)-1]
	var b strings.Builder
	b.Grow(len(inner))
	for i := 0; i < len(inner); {
		if inner[i] != '\\' {
			r, size := utf8.DecodeRuneInString(inner[i:])
			b.WriteRune(r)
			i += size
			continue
		}
		if i+1 >= len(inner) {
			return "", false
		}
		switch inner[i+1] {
		case '"':
			b.WriteByte('"')
			i += 2
		case '\\':
			b.WriteByte('\\')
			i += 2
		case 'b':
			b.WriteByte('\b')
			i += 2
		case 't':
			b.WriteByte('\t')
			i += 2
		case 'n':
			b.WriteByte('\n')
			i += 2
		case 'f':
			b.WriteByte('\f')
			i += 2
		case 'r':
			b.WriteByte('\r')
			i += 2
		case 'u':
			if i+6 > len(inner) {
				return "", false
			}
			v, err := strconv.ParseUint(inner[i+2:i+6], 16, 32)
			if err != nil || v > utf8.MaxRune {
				return "", false
			}
			r := rune(v)
			if !utf8.ValidRune(r) {
				return "", false
			}
			b.WriteRune(r)
			i += 6
		case 'U':
			if i+10 > len(inner) {
				return "", false
			}
			v, err := strconv.ParseUint(inner[i+2:i+10], 16, 32)
			if err != nil || v > utf8.MaxRune {
				return "", false
			}
			r := rune(v)
			if !utf8.ValidRune(r) {
				return "", false
			}
			b.WriteRune(r)
			i += 10
		default:
			return "", false
		}
	}
	return b.String(), true
}

func equalPath(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func hasPathPrefix(full, prefix []string) bool {
	if len(prefix) == 0 || len(full) < len(prefix) {
		return false
	}
	for i := range prefix {
		if full[i] != prefix[i] {
			return false
		}
	}
	return true
}

// isStrictPathPrefix reports whether prefix names a PROPER ancestor table of full: it is shorter
// than full and every segment matches. The root table (len 0) is a strict prefix of any table with
// at least one segment, which is what distinguishes a root-level dotted key (`features.x = true`)
// from a key written inside a subtable of [features].
func isStrictPathPrefix(prefix, full []string) bool {
	if len(prefix) == 0 {
		return len(full) > 0
	}
	return len(prefix) < len(full) && hasPathPrefix(full, prefix)
}

// parseTableHeader parses "[foo.bar]" or "[[foo.bar]]" (with optional quoted keys and trailing comment).
func parseTableHeader(trimmed string) ([]string, bool, bool) {
	if !strings.HasPrefix(trimmed, "[") {
		return nil, false, false
	}
	isArray := strings.HasPrefix(trimmed, "[[")
	openLen := 1
	closeTok := "]"
	if isArray {
		openLen = 2
		closeTok = "]]"
	}

	i := openLen
	inDQ := false
	inSQ := false
	escaped := false
	closeIdx := -1
	for i < len(trimmed) {
		ch := trimmed[i]
		if inDQ {
			if escaped {
				escaped = false
			} else if ch == '\\' {
				escaped = true
			} else if ch == '"' {
				inDQ = false
			}
			i++
			continue
		}
		if inSQ {
			if ch == '\'' {
				inSQ = false
			}
			i++
			continue
		}
		if ch == '"' {
			inDQ = true
			i++
			continue
		}
		if ch == '\'' {
			inSQ = true
			i++
			continue
		}
		if strings.HasPrefix(trimmed[i:], closeTok) {
			closeIdx = i
			break
		}
		i++
	}
	if closeIdx < 0 {
		return nil, false, false
	}
	rest := strings.TrimSpace(trimmed[closeIdx+len(closeTok):])
	if rest != "" && !strings.HasPrefix(rest, "#") {
		return nil, false, false
	}
	keys, ok := parseDottedKey(trimmed[openLen:closeIdx])
	if !ok || len(keys) == 0 {
		return nil, false, false
	}
	return keys, isArray, true
}

// parseAssignmentLHS parses "<dotted-key> = <rhs>" and returns the parsed key segments and index of '='.
func parseAssignmentLHS(line string) ([]string, int, bool) {
	inDQ := false
	inSQ := false
	escaped := false
	eqIdx := -1
	for i := 0; i < len(line); i++ {
		ch := line[i]
		if inDQ {
			if escaped {
				escaped = false
			} else if ch == '\\' {
				escaped = true
			} else if ch == '"' {
				inDQ = false
			}
			continue
		}
		if inSQ {
			if ch == '\'' {
				inSQ = false
			}
			continue
		}
		if ch == '#' {
			break
		}
		if ch == '"' {
			inDQ = true
			continue
		}
		if ch == '\'' {
			inSQ = true
			continue
		}
		if ch == '=' {
			eqIdx = i
			break
		}
	}
	if eqIdx <= 0 {
		return nil, -1, false
	}
	keys, ok := parseDottedKey(line[:eqIdx])
	if !ok || len(keys) == 0 {
		return nil, -1, false
	}
	return keys, eqIdx, true
}

func parseDottedKey(raw string) ([]string, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return nil, false
	}
	var out []string
	i := 0
	for i < len(s) {
		for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
			i++
		}
		if i >= len(s) {
			return nil, false
		}
		var seg string
		switch s[i] {
		case '"':
			end := i + 1
			esc := false
			for end < len(s) {
				if esc {
					esc = false
				} else if s[end] == '\\' {
					esc = true
				} else if s[end] == '"' {
					break
				}
				end++
			}
			if end >= len(s) {
				return nil, false
			}
			unq, ok := parseTomlBasicString(s[i : end+1])
			if !ok {
				return nil, false
			}
			seg = unq
			i = end + 1
		case '\'':
			end := strings.IndexByte(s[i+1:], '\'')
			if end < 0 {
				return nil, false
			}
			seg = s[i+1 : i+1+end]
			i = i + 2 + end
		default:
			start := i
			for i < len(s) && isBareKeyChar(s[i]) {
				i++
			}
			if i == start {
				return nil, false
			}
			seg = s[start:i]
		}
		out = append(out, seg)
		for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
			i++
		}
		if i == len(s) {
			break
		}
		if s[i] != '.' {
			return nil, false
		}
		i++
	}
	return out, len(out) > 0
}

func isBareKeyChar(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '-'
}

// scanTomlLexState tracks multiline basic/literal strings (including 4/5 consecutive closing quotes)
// and bracket depth across a line.
func scanTomlLexState(s string, inBasicML, inLitML bool, bracketDepth int) (bool, bool, int) {
	_, inBasicML, inLitML, bracketDepth = scanTomlLex(s, inBasicML, inLitML, bracketDepth)
	return inBasicML, inLitML, bracketDepth
}

// scanTomlLex is scanTomlLexState that also reports where the value that was open at the start of
// s closes on s: the index just past the delimiter run, quote or bracket that closes it. closedAt
// is -1 when no value was open at the start of s and when the value is still open at the end.
func scanTomlLex(s string, inBasicML, inLitML bool, bracketDepth int) (closedAt int, outBasicML, outLitML bool, outDepth int) {
	wasOpen := inBasicML || inLitML || bracketDepth > 0
	closedAt = -1
	inBasic := false
	inLit := false
	escaped := false

	for i := 0; i < len(s); {
		if wasOpen && closedAt < 0 && !inBasicML && !inLitML && !inBasic && !inLit && bracketDepth == 0 {
			// The token before i closed the value.
			closedAt = i
		}
		if inBasicML {
			if escaped {
				escaped = false
				i++
				continue
			}
			if s[i] == '\\' {
				escaped = true
				i++
				continue
			}
			if strings.HasPrefix(s[i:], `"""`) {
				// TOML v1.0.0 allows 1..2 inner quotes immediately before the closing """ (3..5 quotes total).
				runLen := 3
				for i+runLen < len(s) && s[i+runLen] == '"' && runLen < 5 {
					runLen++
				}
				inBasicML = false
				i += runLen
				continue
			}
			i++
			continue
		}
		if inLitML {
			if strings.HasPrefix(s[i:], `'''`) {
				runLen := 3
				for i+runLen < len(s) && s[i+runLen] == '\'' && runLen < 5 {
					runLen++
				}
				inLitML = false
				i += runLen
				continue
			}
			i++
			continue
		}
		if inBasic {
			if escaped {
				escaped = false
				i++
				continue
			}
			if s[i] == '\\' {
				escaped = true
				i++
				continue
			}
			if s[i] == '"' {
				inBasic = false
			}
			i++
			continue
		}
		if inLit {
			if s[i] == '\'' {
				inLit = false
			}
			i++
			continue
		}

		if s[i] == '#' {
			break
		}
		if strings.HasPrefix(s[i:], `"""`) {
			inBasicML = true
			i += 3
			continue
		}
		if strings.HasPrefix(s[i:], `'''`) {
			inLitML = true
			i += 3
			continue
		}
		switch s[i] {
		case '"':
			inBasic = true
		case '\'':
			inLit = true
		case '[', '{':
			bracketDepth++
		case ']', '}':
			if bracketDepth > 0 {
				bracketDepth--
			}
		}
		i++
	}
	if wasOpen && closedAt < 0 && !inBasicML && !inLitML && !inBasic && !inLit && bracketDepth == 0 {
		// The closing token ends the line.
		closedAt = len(s)
	}
	return closedAt, inBasicML, inLitML, bracketDepth
}
