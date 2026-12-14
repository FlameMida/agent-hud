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
	updated, err := applyCodexWireEdits(existing, bin)
	if err != nil {
		return port.WireResult{}, err
	}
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
	bp := s.codexBackupPath()
	hadBackup := false
	if bRaw, bErr := os.ReadFile(bp); bErr == nil {
		var b codexProviderBackup
		if json.Unmarshal(bRaw, &b) == nil && b.HadPrevious {
			hadBackup = true
			if b.Server != "" || b.Tool != "" {
				restoreVal = fmt.Sprintf("{ server = %s, tool = %s }", tomlQuote(b.Server), tomlQuote(b.Tool))
				restoredCmd = b.Server + "/" + b.Tool
			} else if b.Literal != "" {
				restoreVal = tomlQuote(b.Literal)
				restoredCmd = b.Literal
			}
		}
	}

	// Only remove [mcp_servers.agent-hud] when its command explicitly belongs to agent-hud
	// (never delete a remote HTTP/SSE server entry that has no command field).
	removeMCP := parsed.hasMCPServer && parsed.mcpCommand != "" && isAgentHUDCommand(parsed.mcpCommand)
	updated, restored, err := applyCodexUnwireEdits(existing, restoreVal, removeMCP)
	if err != nil {
		return port.UnwireResult{}, err
	}

	if _, vErr := analyzeCodexTOML(updated); vErr != nil {
		return port.UnwireResult{}, fmt.Errorf("internal error: unwired codex config.toml failed validation: %w", vErr)
	}

	if err := writeAtomicWithPerm(realTarget, []byte(updated), perm); err != nil {
		return port.UnwireResult{}, err
	}
	var skipped string
	if restored {
		// The previous provider is back in config.toml; the backup has done its job.
		_ = os.Remove(bp)
	} else {
		// The backup could not be applied (see applyCodexUnwireEdits). Keep it so
		// the user's previous provider is not silently lost, and do not claim it.
		restoredCmd = ""
		if hadBackup {
			skipped = fmt.Sprintf("the previous status_line_provider could not be restored into %s (its table was redefined in a form agent-hud cannot edit); the backup was kept at %s for a manual restore", sp, bp)
		}
	}

	return port.UnwireResult{
		Host:                "codex",
		SettingsPath:        sp,
		RestoredBackup:      restored,
		RestoredCommand:     restoredCmd,
		SkippedBackupReason: skipped,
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
	// openBracket is the '{' or '[' that is still open when a value does not
	// close on its first line (a multi-line inline table or array), or 0 when
	// the value spans lines because a multi-line string is open.
	openBracket byte
}

type tomlLayout struct {
	hasBOM bool
	lines  []string
	// lineEOLs[i] is the original line terminator of lines[i] ("\"\n\"", "\"\r\n\"" or
	// "" for a final line without one). Kept per line so that render() never
	// rewrites a document that mixes terminators, e.g. inside a multi-line string.
	lineEOLs []string
	// eol is the document's dominant terminator, used for lines the editor inserts.
	eol         string
	sections    []tomlSection
	assignments []tomlAssignment
}

// applyCodexWireEdits returns the wired document, or an error naming the key
// that cannot be written because the user's config defines it (or one of its
// ancestors) in a form the editor cannot change in place: a non-table value
// (`features = "x"`), an array of tables, or a multi-line construct. The caller
// must not write the file in that case: there is no edit that both preserves
// the user's document and installs the key.
func applyCodexWireEdits(src, binPath string) (string, error) {
	doc := parseTomlLayout(src)

	// 1. Set features.tui_extensions_statusline = true.
	if !doc.setKey([]string{"features"}, codexFeatureFlag, "true") {
		return "", uneditableAncestorError(src, []string{"features", codexFeatureFlag})
	}

	// 2. Replace any existing tui.status_line_provider and set the inline table.
	// setKey replaces the key as a whole (subtable, dotted descendants, exact
	// assignment), so no separate delete here: deleting first would drop the
	// user's trailing comment on an exact assignment before setKey could keep it.
	provVal := fmt.Sprintf("{ server = %s, tool = %s }", tomlQuote(codexMCPServerName), tomlQuote(codexStatuslineTool))
	if !doc.setKey([]string{"tui"}, "status_line_provider", provVal) {
		return "", uneditableAncestorError(src, []string{"tui", "status_line_provider"})
	}

	// 3. Upsert [mcp_servers.agent-hud] (handling quoted [mcp_servers."agent-hud"] and removing dotted conflicts).
	mcpPath := []string{"mcp_servers", codexMCPServerName}
	doc.deleteAssignmentsOutsideSection(mcpPath)
	if !doc.setKey(mcpPath, "command", tomlQuote(binPath)) || !doc.setKey(mcpPath, "args", `["mcp"]`) {
		return "", uneditableAncestorError(src, []string{"mcp_servers", codexMCPServerName, "command"})
	}
	// Remove explicit enabled = false so Codex loads the server.
	doc.deleteKeyExact([]string{"mcp_servers", codexMCPServerName, "enabled"})

	return doc.render(), nil
}

// uneditableAncestorError explains which key on the path to fullPath blocks the
// edit and in which form it is defined.
func uneditableAncestorError(src string, fullPath []string) error {
	doc := parseTomlLayout(src)
	for i := 1; i < len(fullPath); i++ {
		if form := doc.uneditableForm(fullPath[:i]); form != "" {
			return fmt.Errorf("config.toml defines %q as %s; agent-hud cannot add %q without rewriting it",
				formatTomlPath(fullPath[:i]), form, formatTomlPath(fullPath))
		}
	}
	return fmt.Errorf("config.toml defines an ancestor of %q in a form agent-hud cannot edit in place", formatTomlPath(fullPath))
}

// uneditableForm returns a human-readable description of how path is defined
// when that definition makes it impossible to add a key under path without
// restructuring the document, or "" when path is editable (absent, a table
// header, a dotted-key table or a single-line inline table).
func (d *tomlLayout) uneditableForm(path []string) string {
	for _, a := range d.assignments {
		if !equalPath(a.fullPath, path) {
			continue
		}
		if a.startLine != a.endLine {
			switch a.openBracket {
			case '{':
				return "a multi-line inline table"
			case '[':
				return "a multi-line array"
			}
			return "a value spanning several lines"
		}
		if _, ok := inlineTableAssignment(d.lines[a.startLine]); ok {
			return ""
		}
		return "a non-table value"
	}
	for _, sec := range d.sections {
		if sec.isArray && equalPath(sec.path, path) {
			return "an array of tables"
		}
	}
	// path may be defined inside a single-line inline table on an ancestor
	// assignment, e.g. `mcp_servers = { agent-hud = "x" }`.
	for _, a := range d.assignments {
		if len(a.fullPath) >= len(path) || !hasPathPrefix(path, a.fullPath) || a.startLine != a.endLine {
			continue
		}
		host, ok := parseInlineHost(d.lines[a.startLine])
		if !ok {
			continue
		}
		if form := inlineUneditableForm(host, path[len(a.fullPath):]); form != "" {
			return form
		}
	}
	return ""
}

// inlineUneditableForm is uneditableForm for a path inside an inline table.
func inlineUneditableForm(host inlineHost, relPath []string) string {
	if len(relPath) == 0 {
		return ""
	}
	if idx := inlineEntryWithKeys(host.entries, relPath); idx >= 0 {
		if _, ok := parseInlineHost("x = " + host.entries[idx].value); ok {
			return ""
		}
		return "a non-table value"
	}
	if inlineEntriesUnder(host.entries, relPath) {
		return "" // implied table: `agent-hud.command = …` defines table agent-hud
	}
	// A shorter dotted key lies on the path: descend when it is a table.
	for _, e := range host.entries {
		if len(e.keys) < len(relPath) && hasPathPrefix(relPath, e.keys) {
			nested, ok := parseInlineHost("x = " + e.value)
			if !ok {
				return "a non-table value"
			}
			return inlineUneditableForm(nested, relPath[len(e.keys):])
		}
	}
	return ""
}

// definedAsNonTable reports whether path is defined in a form that no key can
// be added under.
func (d *tomlLayout) definedAsNonTable(path []string) bool {
	return d.uneditableForm(path) != ""
}

// applyCodexUnwireEdits removes agent-hud's keys and, when restoreProviderVal
// is not empty, puts the user's previous provider back. Restoring is best
// effort: if the table it would go into has since been redefined in a form the
// editor refuses to touch, the removal still goes ahead and restored is false,
// so the caller keeps the backup for the user instead of failing Unwire for
// good.
//
// The one thing it refuses is a removal it cannot complete: when agent-hud's
// provider or MCP server would survive the edit (a multi-line construct puts
// it out of the editor's reach), it returns an error and the caller must leave
// the file untouched. Deleting the server while the provider still names it
// would leave Codex pointing at a server that no longer exists.
func applyCodexUnwireEdits(src, restoreProviderVal string, removeMCP bool) (updated string, restored bool, err error) {
	doc := parseTomlLayout(src)

	// Drop a [tui.status_line_provider] subtable and dotted descendants; an
	// exact `status_line_provider = …` assignment is left for setKey, which
	// either replaces it in place (keeping the user's trailing comment) or,
	// when there is nothing to restore, is removed by deleteKeyExact below.
	doc.deleteSubtable([]string{"tui", "status_line_provider"})
	doc.deleteAssignmentDescendants([]string{"tui", "status_line_provider"})
	if restoreProviderVal != "" && doc.setKey([]string{"tui"}, "status_line_provider", restoreProviderVal) {
		restored = true
	} else {
		doc.deleteKeyExact([]string{"tui", "status_line_provider"})
	}

	if removeMCP {
		mcpPath := []string{"mcp_servers", codexMCPServerName}
		doc.deleteSubtable(mcpPath)
		doc.deleteAssignmentsWithPrefix(mcpPath)
	}

	updated = doc.render()
	// Verify on the parsed result, not on the editor's own bookkeeping: a key
	// inside a multi-line construct is invisible to the line-based deleters and
	// would otherwise be reported as removed while it is still in the file.
	if st, aErr := analyzeCodexTOML(updated); aErr == nil {
		if st.providerOurs {
			return "", false, fmt.Errorf("config.toml still defines tui.status_line_provider for agent-hud after unwire; the key sits in a form agent-hud cannot edit in place")
		}
		if removeMCP && st.hasMCPServer {
			return "", false, fmt.Errorf("config.toml still defines [mcp_servers.%s] after unwire; the table sits in a form agent-hud cannot edit in place", codexMCPServerName)
		}
	}
	return updated, restored, nil
}

func parseTomlLayout(src string) *tomlLayout {
	hasBOM := strings.HasPrefix(src, utf8BOM)
	if hasBOM {
		src = strings.TrimPrefix(src, utf8BOM)
	}
	var lines, eols []string
	for len(src) > 0 {
		i := strings.IndexByte(src, '\n')
		if i < 0 {
			lines = append(lines, src)
			eols = append(eols, "")
			break
		}
		line := src[:i]
		eol := "\n"
		if strings.HasSuffix(line, "\r") {
			line = strings.TrimSuffix(line, "\r")
			eol = "\r\n"
		}
		lines = append(lines, line)
		eols = append(eols, eol)
		src = src[i+1:]
	}
	doc := &tomlLayout{hasBOM: hasBOM, lines: lines, lineEOLs: eols, eol: dominantEOL(eols)}
	doc.rescan()
	return doc
}

// leadingWhitespace returns the spaces and tabs at the start of line.
func leadingWhitespace(line string) string {
	i := 0
	for i < len(line) && (line[i] == ' ' || line[i] == '\t') {
		i++
	}
	return line[:i]
}

// trailingComment returns the comment at the end of assignment a's last line,
// including the whitespace before it ("  # note"), or "" when there is none.
// It is lexically aware: a '#' inside a basic/literal string, or inside an
// inline table or array, is not a comment, and neither is a '#' in a quoted
// key. The lexer state is carried from the assignment's first line, so a
// comment after a multi-line value is found wherever its closing bracket sits
// (`]  # note`, `"mcp"]  # note`, `}  # note`). When the line cannot be lexed
// confidently it returns "" rather than guessing.
func (d *tomlLayout) trailingComment(a tomlAssignment) string {
	// Leading whitespace is not the user's separator: drop it. The whitespace
	// between the value's closing bracket(s) and the '#' is, and stays.
	last := strings.TrimLeft(d.lines[a.endLine], " \t")
	if a.startLine == a.endLine || a.openBracket == 0 {
		// A single-line value, or a multi-line string: the last line starts with
		// the closing delimiter(s) and whatever follows the value is the user's.
		return trailingTomlComment(last)
	}
	// A multi-line inline table or array (openBracket is '{' or '['): carry the
	// lexer state of the lines before the last one, then close exactly the
	// remaining brackets on it. A multi-line string opened inside the value is
	// closed by then (otherwise openBracket would be 0, handled above).
	_, eq, ok := parseAssignmentLHS(d.lines[a.startLine])
	if !ok {
		return ""
	}
	inBasicML, inLitML, depth := scanTomlLexState(d.lines[a.startLine][eq+1:], false, false, 0)
	for i := a.startLine + 1; i < a.endLine; i++ {
		inBasicML, inLitML, depth = scanTomlLexState(d.lines[i], inBasicML, inLitML, depth)
	}
	if inBasicML || inLitML {
		return ""
	}
	// The last line closes exactly `depth` brackets and then ends the value:
	// whatever follows the last closing bracket is the user's separator and
	// comment. A '#' before that point is inside the value. Strings are skipped
	// so a ']' or '#' inside them does not count.
	i := 0
	for depth > 0 && i < len(last) {
		switch last[i] {
		case '"', '\'':
			next := skipTomlString(last, i)
			if next < 0 {
				return ""
			}
			i = next
		case ']', '}':
			depth--
			i++
		case '#':
			return ""
		default:
			i++
		}
	}
	if depth != 0 {
		return ""
	}
	// Keep the whitespace between the closing bracket and the '#'.
	ws := i
	for i < len(last) && (last[i] == ' ' || last[i] == '\t') {
		i++
	}
	if i >= len(last) || last[i] != '#' {
		return ""
	}
	return last[ws:]
}

// trailingTomlComment returns the comment at the end of a single-line
// assignment, or "" when the line has none (see tomlLayout.trailingComment).
func trailingTomlComment(line string) string {
	i := 0
	// Closing brackets/delimiters of a multi-line value's last line. TOML lets
	// up to two extra quotes belong to the string body, so a run of 3–5 quotes
	// is one closing delimiter and must be skipped whole; stopping after three
	// would leave a lone '"' that then reads as a new (unterminated) string.
	for i < len(line) {
		switch {
		case strings.HasPrefix(line[i:], `"""`) || strings.HasPrefix(line[i:], `'''`):
			// Skip the whole run of up to five quotes (TOML: the closing
			// delimiter may be preceded by up to two quotes of the body).
			q := line[i]
			run := 0
			for i < len(line) && line[i] == q && run < 5 {
				i++
				run++
			}
		case line[i] == '}' || line[i] == ']' || line[i] == ',':
			i++
		default:
			goto value
		}
	}
	return ""
value:
	// Either "key = value ..." (a single-line assignment) or the tail of a
	// value. For an assignment, skip the key and '=' so that a '#' in a quoted
	// key cannot be mistaken for a comment either. The tail of a value starts
	// right after the brackets skipped above; skipTomlValue stops at the
	// whitespace that follows, which is then preserved before the '#'.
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
	j := end
	for j < len(line) && (line[j] == ' ' || line[j] == '\t') {
		j++
	}
	if j >= len(line) || line[j] != '#' {
		return ""
	}
	return line[end:]
}

// dominantEOL picks the terminator used for newly inserted lines: CRLF when the
// document contains any CRLF, LF otherwise (an empty document gets LF).
func dominantEOL(eols []string) string {
	for _, e := range eols {
		if e == "\r\n" {
			return "\r\n"
		}
	}
	return "\n"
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

	for i := range d.assignments {
		// Remember why a multi-line value stayed open: an unclosed '{' or '['
		// (a multi-line inline table or array) as opposed to an open string.
		if d.assignments[i].startLine == d.assignments[i].endLine {
			continue
		}
		_, eqIdx, ok := parseAssignmentLHS(d.lines[d.assignments[i].startLine])
		if !ok {
			continue
		}
		rhs := d.lines[d.assignments[i].startLine][eqIdx+1:]
		_, _, depth := scanTomlLexState(rhs, false, false, 0)
		if depth > 0 {
			trimmed := strings.TrimLeft(rhs, " \t")
			if len(trimmed) > 0 && (trimmed[0] == '{' || trimmed[0] == '[') {
				d.assignments[i].openBracket = trimmed[0]
			}
		}
	}

	if curSectionIdx >= 0 {
		d.sections[curSectionIdx].endLine = len(d.lines) - 1
	}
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
	d.spliceLines(start, end)
	d.rescan()
}

// spliceLines replaces the inclusive line range [start, end] with newLines,
// keeping every other line's own terminator. New lines get the document's
// dominant terminator.
func (d *tomlLayout) spliceLines(start, end int, newLines ...string) {
	// A replaced range keeps the terminator of its last line: a mixed-LF/CRLF
	// document must not have the dominant terminator forced onto it.
	eol := d.eol
	if start <= end && end < len(d.lineEOLs) && d.lineEOLs[end] != "" {
		eol = d.lineEOLs[end]
	}
	next := make([]string, 0, len(d.lines)-(end-start+1)+len(newLines))
	nextEOLs := make([]string, 0, len(next))
	next = append(next, d.lines[:start]...)
	nextEOLs = append(nextEOLs, d.lineEOLs[:start]...)
	for _, l := range newLines {
		next = append(next, l)
		nextEOLs = append(nextEOLs, eol)
	}
	next = append(next, d.lines[end+1:]...)
	nextEOLs = append(nextEOLs, d.lineEOLs[end+1:]...)
	d.lines, d.lineEOLs = next, nextEOLs
}

// insertLines inserts newLines after line idx.
func (d *tomlLayout) insertLines(idx int, newLines ...string) {
	d.spliceLines(idx+1, idx, newLines...)
}

// setLine replaces the text of line i, keeping its terminator.
func (d *tomlLayout) setLine(i int, text string) {
	d.lines[i] = text
}

// appendLines adds newLines at the end of the document.
func (d *tomlLayout) appendLines(newLines ...string) {
	for _, l := range newLines {
		d.lines = append(d.lines, l)
		d.lineEOLs = append(d.lineEOLs, d.eol)
	}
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
			break
		}
		sec := d.sections[found]
		start := sec.startLine
		end := d.sectionBodyEnd(found)
		if start > 0 && strings.TrimSpace(d.lines[start-1]) == "" {
			start--
		}
		d.deleteLineRange(start, end)
	}
	d.deleteInlineNested(targetPath, false)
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
			break
		}
		a := d.assignments[found]
		d.deleteLineRange(a.startLine, a.endLine)
	}
	d.deleteInlineNested(prefix, false)
}

// deleteInlineNested removes the entry addressed by path from a single-line
// inline table on an ancestor assignment, e.g. the `agent-hud` entry of
// `mcp_servers = { agent-hud = {…} }` for path mcp_servers.agent-hud. With
// exact set only that key goes; otherwise its dotted descendants go too.
func (d *tomlLayout) deleteInlineNested(path []string, exact bool) {
	for {
		removed := false
		for _, a := range d.assignments {
			if len(a.fullPath) >= len(path) || !hasPathPrefix(path, a.fullPath) || a.startLine != a.endLine {
				continue
			}
			if newLine, ok := deleteInlineTablePath(d.lines[a.startLine], path[len(a.fullPath):], exact); ok {
				d.setLine(a.startLine, newLine)
				removed = true
				break
			}
		}
		if !removed {
			return
		}
		d.rescan()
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

// deleteAssignmentDescendants removes every assignment whose full path is a
// strict descendant of prefix (command.0 under command), plus the dotted
// descendants living inside an ancestor's inline table. Unlike
// deleteAssignmentsWithPrefix it leaves an assignment for prefix itself alone,
// so that an exact key can be replaced in place (keeping its trailing comment)
// rather than deleted and re-created elsewhere in the table.
func (d *tomlLayout) deleteAssignmentDescendants(prefix []string) {
	for {
		found := -1
		for idx, a := range d.assignments {
			if len(a.fullPath) > len(prefix) && hasPathPrefix(a.fullPath, prefix) {
				found = idx
				break
			}
		}
		if found < 0 {
			break
		}
		a := d.assignments[found]
		d.deleteLineRange(a.startLine, a.endLine)
	}
	d.deleteInlineNested(prefix, false)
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
			break
		}
		a := d.assignments[found]
		d.deleteLineRange(a.startLine, a.endLine)
	}
	// The key may also live inside a single-line inline table on an ancestor
	// assignment, e.g. the `enabled` of `agent-hud = { command = "x", enabled = false }`.
	d.deleteInlineNested(fullPath, true)
}

// setKey writes key = valueExpr into the table addressed by secPath, creating
// the table when needed while never producing an illegal TOML redefinition.
// The key is replaced as a whole: when only descendants of it exist
// (`command.0 = []`, `[tui.status_line_provider]`), they are removed first, so
// the new scalar value does not collide with them. An exact existing key is
// instead rewritten in place: surrounding lines are untouched, and a trailing
// comment on the replaced line is carried over.
//
// It returns false when secPath passes through a key that the document defines
// in a form no key can be added under (see uneditableForm), in which case
// nothing is written.
func (d *tomlLayout) setKey(secPath []string, key, valueExpr string) bool {
	fullPath := make([]string, 0, len(secPath)+1)
	fullPath = append(fullPath, secPath...)
	fullPath = append(fullPath, key)

	// 1. If an assignment for this exact fullPath already exists, replace it in place.
	for _, a := range d.assignments {
		if equalPath(a.fullPath, fullPath) {
			old := d.lines[a.startLine]
			lhs := formatKeyRelative(a.section, fullPath)
			replacement := leadingWhitespace(old) + lhs + " = " + valueExpr + d.trailingComment(a)
			d.spliceLines(a.startLine, a.endLine, replacement)
			d.rescan()
			return true
		}
	}
	// The exact key may also live inside a single-line inline table on an
	// ancestor assignment; step 2 rewrites it in place then. Otherwise there
	// may be descendants of the key (`command.0 = []`, `[tui.status_line_provider]`)
	// that the new value would collide with: drop them, as the key is replaced
	// as a whole. Only strict descendants go — an exact assignment would have
	// been replaced by step 1, and deleting here again would be redundant.
	if !d.inlineExactKey(fullPath) {
		d.deleteSubtable(fullPath)
		d.deleteAssignmentDescendants(fullPath)
	}

	// 2. secPath (or an ancestor of it) may have been defined as a single-line inline
	//    table assignment, e.g. `features = { shell_tool = true }` or
	//    `mcp_servers = { agent-hud = { command = "/old" } }`. Appending `[secPath]`
	//    would be an illegal table redefinition, so edit inside the inline table
	//    instead. TOML 1.0 forbids multi-line inline tables, so one line is enough.
	//    The deepest (longest) match wins so that `mcp_servers.agent-hud = {…}` is
	//    preferred over `mcp_servers = {…}` when both exist.
	var inlineHost *tomlAssignment
	for i := range d.assignments {
		a := &d.assignments[i]
		if len(a.fullPath) <= len(secPath) && hasPathPrefix(secPath, a.fullPath) &&
			a.startLine == a.endLine && strings.ContainsRune(d.lines[a.startLine], '{') {
			if inlineHost == nil || len(a.fullPath) > len(inlineHost.fullPath) {
				inlineHost = a
			}
		}
	}
	if inlineHost != nil {
		relPath := secPath[len(inlineHost.fullPath):]
		if newLine, ok := upsertInlineTablePath(d.lines[inlineHost.startLine], relPath, key, valueExpr); ok {
			d.setLine(inlineHost.startLine, newLine)
			d.rescan()
			return true
		}
	}

	// 2b. secPath itself is an assignment the inline path could not handle: a
	//     value that is not a table, or a (non-TOML-1.0) multi-line inline table.
	//     Adding [secPath] would redefine it, so refuse and leave the line alone.
	for _, a := range d.assignments {
		if equalPath(a.fullPath, secPath) {
			return false
		}
	}

	// 3. If the explicit target section header [secPath] already exists, insert right after its body
	//    (before any comment block attached to the next section header).
	for idx, sec := range d.sections {
		if !sec.isArray && equalPath(sec.path, secPath) {
			d.insertLines(d.sectionBodyEnd(idx), formatTomlKey(key)+" = "+valueExpr)
			d.rescan()
			return true
		}
	}

	// 4. If sibling dotted-key assignments already implicitly created secPath
	//    (e.g. features.unified_exec = true or tui.notifications = true),
	//    append another dotted-key line in the same section instead of illegally redefining [secPath].
	//    The sibling must sit in one of secPath's ancestor sections and its dotted
	//    key must pass through secPath; an assignment inside a deeper table such as
	//    `[tui.0]` merely shares the prefix and must not be mistaken for one.
	lastSiblingIdx := -1
	for idx, a := range d.assignments {
		// The sibling's section must be a prefix of secPath — including the
		// empty (top-level) section, which hasPathPrefix does not treat as one.
		inAncestorSection := len(a.section) == 0 || (len(a.section) < len(secPath) && hasPathPrefix(secPath, a.section))
		if !inAncestorSection || !hasPathPrefix(a.fullPath, secPath) || equalPath(a.fullPath, fullPath) {
			continue
		}
		lastSiblingIdx = idx
	}
	if lastSiblingIdx >= 0 {
		a := d.assignments[lastSiblingIdx]
		d.insertLines(a.endLine, formatKeyRelative(a.section, fullPath)+" = "+valueExpr)
		d.rescan()
		return true
	}

	// 5. Append a new section at EOF, unless secPath or one of its ancestors is
	//    already defined in a form the header would illegally redefine (a scalar,
	//    an array of tables, or a multi-line value). Refuse instead of corrupting
	//    the file; the caller reports which key blocked the edit.
	if d.definedAsNonTable(secPath) || d.ancestorIsNonTable(secPath) {
		return false
	}
	if len(d.lines) > 0 && strings.TrimSpace(d.lines[len(d.lines)-1]) != "" {
		d.appendLines("")
	}
	d.appendLines("["+formatTomlPath(secPath)+"]", formatTomlKey(key)+" = "+valueExpr)
	d.rescan()
	return true
}

// inlineExactKey reports whether path is defined as an entry (possibly a
// dotted one) inside a single-line inline table on an ancestor assignment.
func (d *tomlLayout) inlineExactKey(path []string) bool {
	for _, a := range d.assignments {
		if len(a.fullPath) >= len(path) || !hasPathPrefix(path, a.fullPath) || a.startLine != a.endLine {
			continue
		}
		host, ok := parseInlineHost(d.lines[a.startLine])
		if !ok {
			continue
		}
		if inlineHasExact(host, path[len(a.fullPath):]) {
			return true
		}
	}
	return false
}

// inlineHasExact is inlineExactKey for a path inside an inline table.
func inlineHasExact(host inlineHost, relPath []string) bool {
	if len(relPath) == 0 {
		return false
	}
	if inlineEntryWithKeys(host.entries, relPath) >= 0 {
		return true
	}
	for _, e := range host.entries {
		if len(e.keys) < len(relPath) && hasPathPrefix(relPath, e.keys) {
			nested, ok := parseInlineHost("x = " + e.value)
			if !ok {
				continue
			}
			if inlineHasExact(nested, relPath[len(e.keys):]) {
				return true
			}
		}
	}
	return false
}

// ancestorIsNonTable reports whether any proper ancestor of path is defined by
// the document in a form no key can be added under (see uneditableForm): a
// scalar/array assignment (`mcp_servers = ""`), an array-of-tables header
// (`[[mcp_servers]]`), a multi-line value, or a non-table entry inside an
// inline table (`mcp_servers = { agent-hud = "x" }`). Dotted keys, inline
// tables and table headers define tables and do not count.
func (d *tomlLayout) ancestorIsNonTable(path []string) bool {
	for i := 1; i < len(path); i++ {
		if d.uneditableForm(path[:i]) != "" {
			return true
		}
	}
	return false
}

// ── Inline-table editing ──
//
// TOML 1.0 forbids redefining a table and forbids multi-line inline tables, so
// when a key we own already lives inside a single-line inline table such as
// `mcp_servers = { agent-hud = { command = "/old" } }`, the only legal edit is
// inside that line. The helpers below parse such a line with a real value
// scanner (braces, commas and '=' inside strings are never structure) and then
// splice text at byte ranges, so every byte the user wrote — key spelling,
// spacing around '=' and separators, comments after the value — is preserved.

type inlineEntry struct {
	keys  []string
	value string // TOML value text, verbatim (may itself be an inline table)
	// Byte ranges within the host line, so an edit can splice text without
	// re-rendering anything the user wrote.
	start  int // first byte of the key
	vStart int // first byte of the value
	end    int // just past the last byte of the value (excluding trailing spaces)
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

// parseInlineTable parses the single-line inline table whose '{' is at
// line[open]. It returns the entries in document order (with their byte ranges
// relative to line) and the index just past the matching '}'.
func parseInlineTable(line string, open int) ([]inlineEntry, int, bool) {
	if open < 0 || open >= len(line) || line[open] != '{' {
		return nil, 0, false
	}
	closing := skipTomlValue(line, open)
	if closing < 0 {
		return nil, 0, false
	}
	// The content is line[open+1 : closing-1]; the '}' itself is at closing-1.
	contentEnd := closing - 1
	var entries []inlineEntry
	i := open + 1
	for {
		for i < contentEnd && (line[i] == ' ' || line[i] == '\t' || line[i] == ',') {
			i++
		}
		if i >= contentEnd {
			return entries, closing, true
		}
		start := i
		eq := -1
		for j := i; j < contentEnd; j++ {
			c := line[j]
			if c == '"' || c == '\'' {
				next := skipTomlValue(line, j)
				if next < 0 {
					return nil, 0, false
				}
				j = next - 1
				continue
			}
			if c == '=' {
				eq = j
				break
			}
			if c != '.' && c != ' ' && c != '\t' && !isBareKeyChar(c) {
				return nil, 0, false
			}
		}
		if eq < 0 {
			return nil, 0, false
		}
		keys, ok := parseDottedKey(line[start:eq])
		if !ok {
			return nil, 0, false
		}
		vs := eq + 1
		for vs < contentEnd && (line[vs] == ' ' || line[vs] == '\t') {
			vs++
		}
		ve := skipTomlValue(line, vs)
		if ve < 0 || ve > contentEnd {
			return nil, 0, false
		}
		entries = append(entries, inlineEntry{keys: keys, value: line[vs:ve], start: start, vStart: vs, end: ve})
		i = ve
	}
}

// inlineTableAssignment reports whether line is `key = {…}` and returns the
// entries of that inline table.
func inlineTableAssignment(line string) ([]inlineEntry, bool) {
	host, ok := parseInlineHost(line)
	if !ok {
		return nil, false
	}
	return host.entries, true
}

// inlineHost is a parsed single-line inline table assignment together with the
// line it lives on, so edits can be spliced into that line's text.
type inlineHost struct {
	line    string
	entries []inlineEntry
	open    int // index of the '{'
	closing int // index of the '}'
}

// parseInlineHost parses `key = {…}` on line. ok is false for anything else
// (including a multi-line inline table, which TOML 1.0 forbids).
func parseInlineHost(line string) (inlineHost, bool) {
	_, eqIdx, ok := parseAssignmentLHS(line)
	if !ok {
		return inlineHost{}, false
	}
	vs := eqIdx + 1
	for vs < len(line) && (line[vs] == ' ' || line[vs] == '\t') {
		vs++
	}
	if vs >= len(line) || line[vs] != '{' {
		return inlineHost{}, false
	}
	entries, end, ok := parseInlineTable(line, vs)
	if !ok {
		return inlineHost{}, false
	}
	return inlineHost{line: line, entries: entries, open: vs, closing: end - 1}, true
}

// upsertInlineTablePath sets key = valueExpr inside the inline table assigned on
// line, descending through the nested inline tables named by relPath (creating
// missing ones). ok is false when line is not a single-line inline table
// assignment or relPath passes through a non-table value, so the caller can
// fall back to another strategy untouched.
func upsertInlineTablePath(line string, relPath []string, key, valueExpr string) (string, bool) {
	host, ok := parseInlineHost(line)
	if !ok {
		return "", false
	}
	return upsertInline(host, relPath, key, valueExpr)
}

// deleteInlineTablePath removes the entry addressed by relPath from the inline
// table assigned on line. With exact set, only that key goes; otherwise every
// dotted key under relPath goes too (`agent-hud.command`, `agent-hud.env.x`).
// It reports whether such an entry existed and was removed.
func deleteInlineTablePath(line string, relPath []string, exact bool) (string, bool) {
	host, ok := parseInlineHost(line)
	if !ok || len(relPath) == 0 {
		return line, false
	}
	return deleteInline(host, relPath, exact)
}

// inlineEntryWithKeys returns the index of the entry whose key path equals
// path, or -1.
func inlineEntryWithKeys(entries []inlineEntry, path []string) int {
	for i := range entries {
		if equalPath(entries[i].keys, path) {
			return i
		}
	}
	return -1
}

// inlineEntriesUnder reports whether any entry's dotted key lies strictly
// below path (path itself excluded).
func inlineEntriesUnder(entries []inlineEntry, path []string) bool {
	for i := range entries {
		if len(entries[i].keys) > len(path) && hasPathPrefix(entries[i].keys, path) {
			return true
		}
	}
	return false
}

// inlineValueHost parses the inline table held by entry idx as a host of its
// own, prefixed so it is a valid assignment line. Byte ranges of the returned
// host are offset by len(prefix) from the outer value.
func inlineValueHost(host inlineHost, idx int) (inlineHost, string, bool) {
	const prefix = "x = "
	nested, ok := parseInlineHost(prefix + host.entries[idx].value)
	if !ok {
		return inlineHost{}, prefix, false
	}
	return nested, prefix, true
}

// upsertInline returns the host's line with key = valueExpr set inside the
// table addressed by relPath. Splices only the bytes that change: an existing
// entry keeps its key text and the spacing around '=', an appended entry is
// inserted after the last one in the table's separator style, and a missing
// nested table is created in the same style (or as a dotted key when the
// table's other children are dotted keys).
func upsertInline(host inlineHost, relPath []string, key, valueExpr string) (string, bool) {
	target := make([]string, 0, len(relPath)+1)
	target = append(target, relPath...)
	target = append(target, key)

	// The exact key already exists (possibly spelled as a dotted key): replace its value.
	if idx := inlineEntryWithKeys(host.entries, target); idx >= 0 {
		return replaceInlineValue(host, idx, valueExpr), true
	}
	if len(relPath) == 0 {
		return appendInlineEntry(host, nil, formatTomlKey(key), valueExpr), true
	}

	// relPath names an entry of this table. It must be an inline table to go deeper.
	if idx := inlineEntryWithKeys(host.entries, relPath); idx >= 0 {
		nested, prefix, ok := inlineValueHost(host, idx)
		if !ok {
			return "", false // exists but is not a table
		}
		updated, ok := upsertInline(nested, nil, key, valueExpr)
		if !ok {
			return "", false
		}
		newVal, _ := strings.CutPrefix(updated, prefix)
		return replaceInlineValue(host, idx, newVal), true
	}

	// relPath is only implied by dotted keys below it (`agent-hud.command`
	// implies the table agent-hud): add the key in the same dotted spelling,
	// after the last entry of that group.
	if inlineEntriesUnder(host.entries, relPath) {
		return appendInlineEntry(host, relPath, formatTomlPath(target), valueExpr), true
	}

	// relPath does not exist yet: create it as an inline table holding the key.
	child, _ := upsertInline(inlineHost{line: "{}", open: 0, closing: 1}, relPath[1:], key, valueExpr)
	return appendInlineEntry(host, nil, formatTomlKey(relPath[0]), child), true
}

// deleteInline returns the host's line without the entry addressed by relPath,
// and whether such an entry existed. With exact set, only that key goes;
// otherwise every dotted key under relPath goes as well. When only a deeper
// key is addressed (relPath = agent-hud.env) the child table is descended into.
func deleteInline(host inlineHost, relPath []string, exact bool) (string, bool) {
	// Collect, on the original text, every byte range to drop. An entry with a
	// successor gives up the separator that follows it; the last entry gives up
	// the separator before it and the whitespace up to the closing brace.
	trailStart := host.closing
	for trailStart > host.open+1 && (host.line[trailStart-1] == ' ' || host.line[trailStart-1] == '\t') {
		trailStart--
	}
	type span struct{ from, to int }
	gone := make([]bool, len(host.entries))
	for idx, e := range host.entries {
		gone[idx] = equalPath(e.keys, relPath) || (!exact && len(e.keys) > len(relPath) && hasPathPrefix(e.keys, relPath))
	}
	// Removed entries are taken in consecutive runs. A run gives up exactly one
	// separator: the one before it when an earlier entry survives, otherwise the
	// one after it, up to the next surviving entry or, if there is none, the
	// whitespace before the closing brace.
	var drops []span
	for idx := 0; idx < len(host.entries); {
		if !gone[idx] {
			idx++
			continue
		}
		last := idx
		for last+1 < len(host.entries) && gone[last+1] {
			last++
		}
		from, to := host.entries[idx].start, trailStart
		if idx > 0 {
			from = host.entries[idx-1].end
			to = host.entries[last].end
		} else {
			for j := last + 1; j < len(host.entries); j++ {
				if !gone[j] {
					to = host.entries[j].start
					break
				}
			}
		}
		drops = append(drops, span{from, to})
		idx = last + 1
	}
	allGone := len(host.entries) > 0
	for _, g := range gone {
		allGone = allGone && g
	}
	if allGone {
		// The table becomes empty: the whitespace inside carries no meaning.
		return host.line[:host.open+1] + " " + host.line[host.closing:], true
	}
	if len(drops) > 0 {
		var b strings.Builder
		last := 0
		for _, d := range drops { // entries are in document order
			if d.from < last {
				d.from = last
			}
			b.WriteString(host.line[last:d.from])
			last = d.to
		}
		b.WriteString(host.line[last:])
		return b.String(), true
	}
	// Nothing at this level: descend into the child table named by relPath[0].
	if len(relPath) < 2 {
		return host.line, false
	}
	idx := inlineEntryWithKeys(host.entries, relPath[:1])
	if idx < 0 {
		return host.line, false
	}
	nested, prefix, ok := inlineValueHost(host, idx)
	if !ok {
		return host.line, false
	}
	updated, removed := deleteInline(nested, relPath[1:], exact)
	if !removed {
		return host.line, false
	}
	newVal, _ := strings.CutPrefix(updated, prefix)
	return replaceInlineValue(host, idx, newVal), true
}

// appendInlineEntry returns the host's line with `lhs = valueExpr` added as a
// new entry. With after empty it goes after the last entry; otherwise after
// the last entry whose dotted key lies under after, so a dotted-key group stays
// together. The table's separator style is reused.
func appendInlineEntry(host inlineHost, after []string, lhs, valueExpr string) string {
	entry := lhs + " = " + valueExpr
	lastEnd := -1
	for _, e := range host.entries {
		if len(after) == 0 || equalPath(e.keys, after) || (len(e.keys) > len(after) && hasPathPrefix(e.keys, after)) {
			lastEnd = e.end
		}
	}
	if lastEnd >= 0 {
		sep := inlineSeparator(host)
		return host.line[:lastEnd] + "," + sep + entry + host.line[lastEnd:]
	}
	// No entry to follow (empty table): put the entry between the braces. Any
	// whitespace there carries no meaning, so it is normalised to one space on
	// each side; a trailing comma, if the user wrote one, is kept.
	inner := host.line[host.open+1 : host.closing]
	if comma := strings.IndexByte(inner, ','); comma >= 0 && strings.TrimSpace(strings.ReplaceAll(inner, ",", "")) == "" {
		at := host.open + 1 + comma
		return host.line[:at] + " " + entry + " " + host.line[at:]
	}
	return host.line[:host.open+1] + " " + entry + " " + host.line[host.closing:]
}

// inlineSeparator returns the whitespace the host uses after a ',' separator.
func inlineSeparator(host inlineHost) string {
	if len(host.entries) < 2 {
		return " "
	}
	between := host.line[host.entries[0].end:host.entries[1].start]
	comma := strings.IndexByte(between, ',')
	if comma < 0 {
		return " "
	}
	after := between[comma+1:]
	if after != strings.TrimSpace(after) || strings.ContainsAny(after, ",#") {
		return " "
	}
	return after
}

// replaceInlineValue returns the host's line with entry idx's value replaced.
func replaceInlineValue(host inlineHost, idx int, value string) string {
	e := host.entries[idx]
	return host.line[:e.vStart] + value + host.line[e.end:]
}

func (d *tomlLayout) render() string {
	// Trim leading/trailing blank lines (the one intentional normalisation).
	lines, eols := d.lines, d.lineEOLs
	for len(lines) > 0 && strings.TrimSpace(lines[0]) == "" {
		lines, eols = lines[1:], eols[1:]
	}
	for len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) == "" {
		lines, eols = lines[:len(lines)-1], eols[:len(eols)-1]
	}
	var body string
	if len(lines) > 0 {
		// Re-emit every line with its own terminator; a document that mixes LF and
		// CRLF (legally, inside multi-line strings) must come back byte-identical,
		// and that includes the final line: an LF document that merely contains a
		// CRLF somewhere keeps its final LF. Only a line that had no terminator
		// (the source did not end with a newline, or the line is new) gets the
		// document's dominant one, so the result always ends with a newline.
		var b strings.Builder
		for i, l := range lines {
			b.WriteString(l)
			if eols[i] == "" {
				b.WriteString(d.eol)
			} else {
				b.WriteString(eols[i])
			}
		}
		body = b.String()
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
	return slices.Equal(a, b)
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
