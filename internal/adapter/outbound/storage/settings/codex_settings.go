package settings

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/BurntSushi/toml"

	"github.com/maverick/agent-hud/internal/adapter/outbound/storage/paths"
	"github.com/maverick/agent-hud/internal/port"
)

const (
	codexMCPServerName  = "agent-hud"
	codexStatuslineTool = "statusline"
	codexFeatureFlag    = "tui_extensions_statusline"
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
	mcpEnabled       bool
	hasEnabledPlugin bool
}

func analyzeCodexTOML(raw string) (codexParsedState, error) {
	var st codexParsedState
	if strings.TrimSpace(raw) == "" {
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
		st.StatusMessage = fmt.Sprintf("foreign status_line_provider configured (%s/%s)", parsed.providerServer, parsed.providerTool)
	case parsed.hasMCPServer && !parsed.mcpEnabled:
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

	replaced := false
	backupPath := ""
	createdFreshBackup := false
	if parsed.providerForeign {
		if !opts.Replace {
			return port.WireResult{}, port.ErrForeignStatusLine
		}
		backupPath = s.codexBackupPath()
		_, hadBackup := os.Stat(backupPath)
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
		createdFreshBackup = errors.Is(hadBackup, os.ErrNotExist)
		replaced = true
	}

	updated := applyCodexWireEdits(existing, bin)

	// Mandatory post-edit BurntSushi/toml round-trip verification before touching disk.
	verified, vErr := analyzeCodexTOML(updated)
	if vErr != nil {
		if createdFreshBackup && backupPath != "" {
			_ = os.Remove(backupPath)
		}
		return port.WireResult{}, fmt.Errorf("internal error: edited codex config.toml failed validation: %w", vErr)
	}
	if !verified.featureEnabled || !verified.providerOurs || !verified.hasMCPServer || !verified.mcpEnabled || verified.mcpCommand != bin {
		if createdFreshBackup && backupPath != "" {
			_ = os.Remove(backupPath)
		}
		return port.WireResult{}, fmt.Errorf("internal error: edited codex config.toml did not satisfy expected state (%+v)", verified)
	}

	if err := writeAtomicWithPerm(realTarget, []byte(updated), perm); err != nil {
		if createdFreshBackup && backupPath != "" {
			_ = os.Remove(backupPath)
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

	removeMCP := parsed.hasMCPServer && (parsed.mcpCommand == "" || isAgentHUDCommand(parsed.mcpCommand))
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

// ── Lexical-aware surgical TOML editor (100% comment/formatting/multiline-string preserving) ──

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
}

type tomlLayout struct {
	lines       []string
	eol         string
	sections    []tomlSection
	assignments []tomlAssignment
}

func applyCodexWireEdits(src, binPath string) string {
	doc := parseTomlLayout(src)

	// 1. Set features.tui_extensions_statusline = true.
	doc.setKey([]string{"features"}, codexFeatureFlag, "true")

	// 2. Replace any existing tui.status_line_provider subtable/dotted keys and set inline table under [tui].
	doc.deleteSubtable([]string{"tui", "status_line_provider"})
	doc.deleteAssignmentsWithPrefix([]string{"tui", "status_line_provider"})
	provVal := fmt.Sprintf("{ server = %s, tool = %s }", tomlQuote(codexMCPServerName), tomlQuote(codexStatuslineTool))
	doc.setKey([]string{"tui"}, "status_line_provider", provVal)

	// 3. Upsert [mcp_servers.agent-hud] (handling quoted [mcp_servers."agent-hud"] and removing dotted conflicts).
	mcpPath := []string{"mcp_servers", codexMCPServerName}
	doc.deleteAssignmentsOutsideSection(mcpPath)
	doc.setKey(mcpPath, "command", tomlQuote(binPath))
	doc.setKey(mcpPath, "args", `["mcp"]`)
	// If enabled = false was explicitly set in [mcp_servers.agent-hud], re-enable it.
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
	doc := &tomlLayout{lines: lines, eol: eol}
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
					fullPath:  full,
					section:   append([]string(nil), curSection...),
					startLine: i,
					endLine:   i,
				})
				pendingAssignIdx = len(d.assignments) - 1
				// Advance lexical state starting right after '='.
				inBasicML, inLitML, bracketDepth = scanTomlLexState(line[eqIdx+1:], inBasicML, inLitML, bracketDepth)
				if !inBasicML && !inLitML && bracketDepth == 0 {
					pendingAssignIdx = -1
				}
				continue
			}
		}

		// Continue multiline assignment or multiline string.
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

func (d *tomlLayout) deleteSubtable(targetPath []string) {
	for {
		found := -1
		for idx, sec := range d.sections {
			if !sec.isArray && equalPath(sec.path, targetPath) {
				found = idx
				break
			}
		}
		if found < 0 {
			return
		}
		sec := d.sections[found]
		start := sec.startLine
		end := sec.endLine
		// Trim trailing blank lines inside the removed section, keeping one blank line if both sides have content.
		for end > start && strings.TrimSpace(d.lines[end]) == "" {
			end--
		}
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

func (d *tomlLayout) deleteKeyExact(fullPath []string) {
	for {
		found := -1
		for idx, a := range d.assignments {
			if equalPath(a.fullPath, fullPath) {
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

	// 1. If an assignment for this exact fullPath already exists, replace it in place!
	for _, a := range d.assignments {
		if equalPath(a.fullPath, fullPath) {
			lhs := formatKeyRelative(a.section, fullPath)
			newLine := lhs + " = " + valueExpr
			// Replace span [startLine..endLine] with single line.
			next := make([]string, 0, len(d.lines)-(a.endLine-a.startLine))
			next = append(next, d.lines[:a.startLine]...)
			next = append(next, newLine)
			next = append(next, d.lines[a.endLine+1:]...)
			d.lines = next
			d.rescan()
			return
		}
	}

	// 2. If the target section header already exists, insert right after the last non-blank line in that section.
	for _, sec := range d.sections {
		if !sec.isArray && equalPath(sec.path, secPath) {
			insertAfter := sec.endLine
			for insertAfter > sec.startLine && strings.TrimSpace(d.lines[insertAfter]) == "" {
				insertAfter--
			}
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

	// 3. Append a new section at EOF.
	if len(d.lines) > 0 && strings.TrimSpace(d.lines[len(d.lines)-1]) != "" {
		d.lines = append(d.lines, "")
	}
	d.lines = append(d.lines, "["+formatTomlPath(secPath)+"]")
	d.lines = append(d.lines, formatTomlKey(key)+" = "+valueExpr)
	d.rescan()
}

func (d *tomlLayout) render() string {
	// Collapse excessive leading blank lines while keeping internal formatting intact.
	lines := d.lines
	for len(lines) > 0 && strings.TrimSpace(lines[0]) == "" {
		lines = lines[1:]
	}
	for len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) == "" {
		lines = lines[:len(lines)-1]
	}
	if len(lines) == 0 {
		return ""
	}
	return strings.Join(lines, d.eol) + d.eol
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
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '-') {
			return false
		}
	}
	return true
}

func tomlQuote(s string) string {
	return strconv.Quote(s)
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

	// Find matching close bracket outside quotes.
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
			unq, err := strconv.Unquote(s[i : end+1])
			if err != nil {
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

// scanTomlLexState tracks multiline basic/literal strings and bracket depth across a line.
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
				inBasicML = false
				i += 3
				continue
			}
			i++
			continue
		}
		if inLitML {
			if strings.HasPrefix(s[i:], `'''`) {
				inLitML = false
				i += 3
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
