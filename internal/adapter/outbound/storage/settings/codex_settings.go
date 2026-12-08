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

func (s *JSONSettingsStore) codexBackupPath() string {
	return filepath.Join(paths.DataDir(s.env), "backups", "codex-statusline.json")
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
	if _, bErr := os.Stat(s.codexBackupPath()); bErr == nil {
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
		backupPath = s.codexBackupPath()
		if oldB, rErr := os.ReadFile(backupPath); rErr == nil {
			prevBackupBytes = oldB
			hadPrevBackup = true
		}
		if err := writeCodexBackup(backupPath, codexProviderBackup{
			Host:        "codex",
			BackedUpAt:  time.Now().UTC().Format(time.RFC3339),
			HadPrevious: true,
			Server:      parsed.providerServer,
			Tool:        parsed.providerTool,
			Literal:     parsed.providerLiteral,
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
	bp := s.codexBackupPath()
	if bRaw, bErr := os.ReadFile(bp); bErr == nil {
		var b codexProviderBackup
		if json.Unmarshal(bRaw, &b) == nil && b.HadPrevious {
			if b.Server != "" || b.Tool != "" {
				restoreVal = fmt.Sprintf("{ server = %s, tool = %s }", tomlQuote(b.Server), tomlQuote(b.Tool))
				restoredCmd = b.Server + "/" + b.Tool
				restoredBackup = true
			} else if b.Literal != "" {
				restoreVal = tomlQuote(b.Literal)
				restoredCmd = b.Literal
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
	hasBOM      bool
	lines       []string
	eol         string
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

func parseTomlLayout(src string) *tomlLayout {
	hasBOM := strings.HasPrefix(src, utf8BOM)
	if hasBOM {
		src = strings.TrimPrefix(src, utf8BOM)
	}
	eol := "\n"
	if strings.Contains(src, "\r\n") {
		eol = "\r\n"
	}
	norm := strings.ReplaceAll(src, "\r\n", "\n")
	var lines []string
	if norm != "" {
		norm = strings.TrimSuffix(norm, "\n")
		lines = strings.Split(norm, "\n")
	}
	doc := &tomlLayout{hasBOM: hasBOM, lines: lines, eol: eol}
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
	d.lines = append(d.lines[:start], d.lines[end+1:]...)
	d.rescan()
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
		if start > 0 && strings.TrimSpace(d.lines[start-1]) == "" {
			start--
		}
		d.deleteLineRange(start, end)
	}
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

func (d *tomlLayout) setKey(secPath []string, key, valueExpr string) {
	fullPath := make([]string, 0, len(secPath)+1)
	fullPath = append(fullPath, secPath...)
	fullPath = append(fullPath, key)

	// 1. If an assignment for this exact fullPath already exists, replace it in place.
	for _, a := range d.assignments {
		if equalPath(a.fullPath, fullPath) {
			lhs := formatKeyRelative(a.section, fullPath)
			newLine := lhs + " = " + valueExpr
			next := make([]string, 0, len(d.lines)-(a.endLine-a.startLine))
			next = append(next, d.lines[:a.startLine]...)
			next = append(next, newLine)
			next = append(next, d.lines[a.endLine+1:]...)
			d.lines = next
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
			insertAfter := d.sectionBodyEnd(idx)
			newLine := formatTomlKey(key) + " = " + valueExpr
			next := make([]string, 0, len(d.lines)+1)
			next = append(next, d.lines[:insertAfter+1]...)
			next = append(next, newLine)
			next = append(next, d.lines[insertAfter+1:]...)
			d.lines = next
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
		newLine := lhs + " = " + valueExpr
		next := make([]string, 0, len(d.lines)+1)
		next = append(next, d.lines[:a.endLine+1]...)
		next = append(next, newLine)
		next = append(next, d.lines[a.endLine+1:]...)
		d.lines = next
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
	if len(d.lines) > 0 && strings.TrimSpace(d.lines[len(d.lines)-1]) != "" {
		d.lines = append(d.lines, "")
	}
	d.lines = append(d.lines, "["+formatTomlPath(secPath)+"]")
	d.lines = append(d.lines, formatTomlKey(key)+" = "+valueExpr)
	d.rescan()
}

// upsertInlineTableKey sets key=valueExpr inside a single-line TOML inline table assignment,
// replacing an existing entry for key in place (so the result never carries a duplicate key) and
// appending it otherwise. Trailing comments after the closing brace are preserved.
func upsertInlineTableKey(line, key, valueExpr string) (string, bool) {
	_, eqIdx, ok := parseAssignmentLHS(line)
	if !ok {
		return "", false
	}
	rhs := line[eqIdx+1:]
	openRel := strings.IndexByte(rhs, '{')
	closeRel := strings.LastIndexByte(rhs, '}')
	if openRel < 0 || closeRel <= openRel {
		return "", false
	}
	openIdx := eqIdx + 1 + openRel
	closeIdx := eqIdx + 1 + closeRel
	inner := line[openIdx+1 : closeIdx]
	entry := formatTomlKey(key) + " = " + valueExpr
	if strings.TrimSpace(inner) == "" {
		return line[:openIdx+1] + " " + entry + " " + line[closeIdx:], true
	}

	// Split the existing body into top-level entries, respecting nested braces, brackets and quotes.
	parts := splitInlineTableEntries(inner)
	for i, part := range parts {
		k, _, ok := parseAssignmentLHS(part)
		if ok && len(k) == 1 && k[0] == key {
			parts[i] = entry
			return line[:openIdx+1] + " " + strings.Join(parts, ", ") + " " + line[closeIdx:], true
		}
	}
	return line[:closeIdx] + ", " + entry + " " + line[closeIdx:], true
}

// splitInlineTableEntries splits the body of an inline table on top-level commas.
func splitInlineTableEntries(body string) []string {
	var (
		parts      []string
		depth      int
		inDQ, inSQ bool
		escaped    bool
		start      int
	)
	for i := 0; i < len(body); i++ {
		ch := body[i]
		switch {
		case inDQ:
			if escaped {
				escaped = false
			} else if ch == '\\' {
				escaped = true
			} else if ch == '"' {
				inDQ = false
			}
		case inSQ:
			if ch == '\'' {
				inSQ = false
			}
		case ch == '"':
			inDQ = true
		case ch == '\'':
			inSQ = true
		case ch == '{' || ch == '[':
			depth++
		case ch == '}' || ch == ']':
			depth--
		case ch == ',' && depth == 0:
			parts = append(parts, strings.TrimSpace(body[start:i]))
			start = i + 1
		}
	}
	if trimmed := strings.TrimSpace(body[start:]); trimmed != "" {
		parts = append(parts, trimmed)
	}
	return parts
}

// deleteInlineTableKeys removes the given keys from the single-line inline table assigned to
// fullPath (e.g. `status_line = { command = "..." }`). It reports whether anything changed and
// whether the inline table became empty (so the caller can drop the whole assignment).
// Assignments inside an array-of-tables element are skipped for the same reason as deleteKeyExact.
func (d *tomlLayout) deleteInlineTableKeys(fullPath, keys []string) (changed bool, empty bool) {
	for _, a := range d.assignments {
		if a.inArrayTable || !equalPath(a.fullPath, fullPath) || a.startLine != a.endLine {
			continue
		}
		line := d.lines[a.startLine]
		_, eqIdx, ok := parseAssignmentLHS(line)
		if !ok {
			return false, false
		}
		rhs := line[eqIdx+1:]
		openRel := strings.IndexByte(rhs, '{')
		closeRel := strings.LastIndexByte(rhs, '}')
		if openRel < 0 || closeRel <= openRel {
			return false, false
		}
		openIdx := eqIdx + 1 + openRel
		closeIdx := eqIdx + 1 + closeRel
		parts := splitInlineTableEntries(line[openIdx+1 : closeIdx])
		kept := parts[:0]
		for _, part := range parts {
			k, _, ok := parseAssignmentLHS(part)
			if ok && len(k) == 1 && containsString(keys, k[0]) {
				changed = true
				continue
			}
			kept = append(kept, part)
		}
		if !changed {
			return false, false
		}
		if len(kept) == 0 {
			// Drop the assignment line entirely (plus a comment-only remainder, if any).
			d.deleteLineRange(a.startLine, a.endLine)
			return true, true
		}
		d.lines[a.startLine] = line[:openIdx+1] + " " + strings.Join(kept, ", ") + " " + line[closeIdx:]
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

func (d *tomlLayout) render() string {
	lines := d.lines
	for len(lines) > 0 && strings.TrimSpace(lines[0]) == "" {
		lines = lines[1:]
	}
	for len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) == "" {
		lines = lines[:len(lines)-1]
	}
	var body string
	if len(lines) > 0 {
		body = strings.Join(lines, d.eol) + d.eol
	}
	if d.hasBOM {
		return utf8BOM + body
	}
	return body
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
	inBasic := false
	inLit := false
	escaped := false

	for i := 0; i < len(s); {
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
	return inBasicML, inLitML, bracketDepth
}
