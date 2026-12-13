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
	Host                string `json:"host"`
	BackedUpAt          string `json:"backedUpAt"`
	HadPrevious         bool   `json:"hadPrevious"`
	Server              string `json:"server,omitempty"`
	Tool                string `json:"tool,omitempty"`
	Literal             string `json:"literal,omitempty"`
	FeaturePrevious     string `json:"featurePrevious,omitempty"` // "absent" | "false" | "true"
	ReplacedMCPTableRaw string `json:"replacedMcpTableRaw,omitempty"`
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
	hasProvider       bool
	providerLiteral   string // e.g. "default"
	providerServer    string
	providerTool      string
	providerOurs      bool
	providerForeign   bool
	providerOwnership OwnershipState
	featureEnabled    bool
	featureState      string // "absent" | "false" | "true"
	hasMCPServer      bool
	mcpCommand        string
	mcpArgs           []string
	mcpHasURL         bool
	mcpEnabled        bool
	mcpOwnership      OwnershipState
	hasEnabledPlugin  bool
}

func analyzeCodexTOML(raw string) (codexParsedState, error) {
	st := codexParsedState{
		providerOwnership: OwnershipNone,
		featureState:      "absent",
		mcpOwnership:      OwnershipNone,
	}
	trimmed := strings.TrimPrefix(raw, utf8BOM)
	if strings.TrimSpace(trimmed) == "" {
		return st, nil
	}
	var doc map[string]any
	if _, err := toml.Decode(raw, &doc); err != nil {
		return st, err
	}

	// 1. Inspect features.tui_extensions_statusline (three-state: absent / false / true)
	if feat, ok := doc["features"].(map[string]any); ok {
		if rawFlag, exists := feat[codexFeatureFlag]; exists {
			if b, ok := rawFlag.(bool); ok {
				if b {
					st.featureEnabled = true
					st.featureState = "true"
				} else {
					st.featureState = "false"
				}
			}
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
					st.providerOwnership = OwnershipForeign
				}
			case map[string]any:
				srv, _ := v["server"].(string)
				tool, _ := v["tool"].(string)
				st.providerServer = strings.TrimSpace(srv)
				st.providerTool = strings.TrimSpace(tool)
				if st.providerServer == codexMCPServerName && st.providerTool == codexStatuslineTool {
					st.providerOurs = true
					st.providerOwnership = OwnershipOwned
				} else if st.providerServer != "" || st.providerTool != "" {
					st.providerForeign = true
					st.providerOwnership = OwnershipForeign
				} else if len(v) > 0 {
					st.providerForeign = true
					st.providerOwnership = OwnershipUnknown
				}
			default:
				st.providerForeign = true
				st.providerOwnership = OwnershipUnknown
			}
		}
	}

	// 3. Inspect mcp_servers["agent-hud"]
	if mcps, ok := doc["mcp_servers"].(map[string]any); ok {
		if rawEntry, exists := mcps[codexMCPServerName]; exists {
			st.hasMCPServer = true
			if ahud, ok := rawEntry.(map[string]any); ok {
				st.mcpEnabled = true // Codex defaults enabled=true when omitted
				if u, ok := ahud["url"].(string); ok && strings.TrimSpace(u) != "" {
					st.mcpHasURL = true
				}
				if cmd, ok := ahud["command"].(string); ok {
					st.mcpCommand = strings.TrimSpace(cmd)
				}
				hasNonStringArg := false
				if rawArgs, ok := ahud["args"].([]any); ok {
					st.mcpArgs = make([]string, 0, len(rawArgs))
					for _, a := range rawArgs {
						if sArg, ok := a.(string); ok {
							st.mcpArgs = append(st.mcpArgs, sArg)
						} else {
							hasNonStringArg = true
						}
					}
				} else if _, hasArgs := ahud["args"]; hasArgs {
					hasNonStringArg = true
				}
				if en, ok := ahud["enabled"].(bool); ok {
					st.mcpEnabled = en
				}
				if hasNonStringArg {
					st.mcpOwnership = OwnershipForeign
				} else {
					st.mcpOwnership = ClassifyCodexMCPOwnership(true, st.mcpCommand, st.mcpArgs, st.mcpHasURL)
				}
			} else {
				st.mcpOwnership = OwnershipUnknown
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
		Ownership:    string(OwnershipNone),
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
	mcpConflict := parsed.mcpOwnership.IsBlockingConflict()
	provConflict := parsed.providerOwnership.IsBlockingConflict()
	st.ForeignOwner = provConflict || mcpConflict

	switch {
	case provConflict:
		st.Ownership = string(parsed.providerOwnership)
	case mcpConflict:
		st.Ownership = string(parsed.mcpOwnership)
	case parsed.providerOurs || parsed.mcpOwnership == OwnershipOwned || parsed.hasEnabledPlugin:
		st.Ownership = string(OwnershipOwned)
	default:
		st.Ownership = string(OwnershipNone)
	}

	hasWorkingMCP := (parsed.hasMCPServer && parsed.mcpEnabled && parsed.mcpOwnership == OwnershipOwned) || parsed.hasEnabledPlugin
	st.Wired = parsed.providerOurs && parsed.featureEnabled && hasWorkingMCP && !mcpConflict

	switch {
	case st.Wired:
		st.StatusMessage = "wired"
	case provConflict:
		if parsed.providerLiteral != "" {
			st.StatusMessage = fmt.Sprintf("foreign status_line_provider configured (%q)", parsed.providerLiteral)
		} else {
			st.StatusMessage = fmt.Sprintf("foreign status_line_provider configured (%s/%s)", parsed.providerServer, parsed.providerTool)
		}
	case mcpConflict:
		st.StatusMessage = "foreign [mcp_servers.agent-hud] entry configured"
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
	var origBytes []byte
	hadOrigFile := false
	if raw, rErr := os.ReadFile(realTarget); rErr == nil {
		origBytes = raw
		hadOrigFile = true
		existing = string(raw)
	} else if !errors.Is(rErr, os.ErrNotExist) {
		return port.WireResult{}, rErr
	}

	parsed, err := analyzeCodexTOML(existing)
	if err != nil {
		return port.WireResult{}, fmt.Errorf("parse %s: %w", sp, err)
	}

	mcpConflict := parsed.mcpOwnership.IsBlockingConflict()
	provConflict := parsed.providerOwnership.IsBlockingConflict()
	if (provConflict || mcpConflict) && !opts.Replace {
		return port.WireResult{}, port.ErrForeignStatusLine
	}

	// Capture raw foreign [mcp_servers.agent-hud] table before editing if being replaced.
	replacedMCPRaw := ""
	if mcpConflict {
		replacedMCPRaw = extractCodexMCPTableRaw(existing)
	}

	// Compute edited TOML and verify via BurntSushi/toml in memory BEFORE mutating any backup or disk file.
	updated := applyCodexWireEdits(existing, bin, mcpConflict)
	verified, vErr := analyzeCodexTOML(updated)
	if vErr != nil {
		return port.WireResult{}, fmt.Errorf("internal error: edited codex config.toml failed validation: %w", vErr)
	}
	if !verified.featureEnabled || !verified.providerOurs || !verified.hasMCPServer || !verified.mcpEnabled || verified.mcpHasURL || verified.mcpCommand != bin || !slices.Equal(verified.mcpArgs, []string{"mcp"}) {
		return port.WireResult{}, fmt.Errorf("internal error: edited codex config.toml did not satisfy expected state (%+v)", verified)
	}

	replaced := provConflict || mcpConflict
	backupPath := s.codexBackupPath()
	var prevBackupBytes []byte
	hadPrevBackup := false
	var existingBackup codexProviderBackup
	if oldB, rErr := os.ReadFile(backupPath); rErr == nil {
		prevBackupBytes = oldB
		hadPrevBackup = true
		_ = json.Unmarshal(oldB, &existingBackup)
	}

	nextBackup := existingBackup
	nextBackup.Host = "codex"
	nextBackup.BackedUpAt = time.Now().UTC().Format(time.RFC3339)
	if !hadPrevBackup || nextBackup.FeaturePrevious == "" {
		nextBackup.FeaturePrevious = parsed.featureState
	}
	if provConflict {
		nextBackup.HadPrevious = true
		nextBackup.Server = parsed.providerServer
		nextBackup.Tool = parsed.providerTool
		nextBackup.Literal = parsed.providerLiteral
	}
	if mcpConflict && replacedMCPRaw != "" {
		nextBackup.ReplacedMCPTableRaw = replacedMCPRaw
	}

	if err := writeCodexBackup(backupPath, nextBackup); err != nil {
		return port.WireResult{}, fmt.Errorf("backup codex status_line_provider: %w", err)
	}

	if err := writeAtomicWithPerm(realTarget, []byte(updated), perm); err != nil {
		if hadPrevBackup {
			_ = writeAtomicWithPerm(backupPath, prevBackupBytes, 0o600)
		} else {
			_ = os.Remove(backupPath)
		}
		return port.WireResult{}, err
	}

	if wsErr := s.writeWireState(WireStateRecord{
		Host:          "codex",
		BinaryPath:    bin,
		SettingsPath:  sp,
		StatusLineCmd: bin + " mcp",
		ContentSHA256: sha256HexBytes([]byte(updated)),
	}); wsErr != nil {
		rollbackFileBytes(realTarget, hadOrigFile, origBytes, perm)
		if hadPrevBackup {
			_ = writeAtomicWithPerm(backupPath, prevBackupBytes, 0o600)
		} else {
			_ = os.Remove(backupPath)
		}
		return port.WireResult{}, fmt.Errorf("write wire-state for codex: %w", wsErr)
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
	if parsed.providerOwnership.IsBlockingConflict() {
		return port.UnwireResult{}, port.ErrForeignStatusLine
	}

	var restoreVal string
	var restoredCmd string
	restoredBackup := false
	var featureRestore string
	var restoreMCPRaw string
	hasBackupFile := false
	bp := s.codexBackupPath()
	if bRaw, bErr := os.ReadFile(bp); bErr == nil {
		var b codexProviderBackup
		if json.Unmarshal(bRaw, &b) == nil {
			hasBackupFile = true
			featureRestore = b.FeaturePrevious
			restoreMCPRaw = b.ReplacedMCPTableRaw
			if b.HadPrevious {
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
	}

	// Only remove [mcp_servers.agent-hud] when its ownership is strictly verified as agent-hud
	// (never delete a remote HTTP/SSE server entry or third-party command).
	removeMCP := parsed.mcpOwnership == OwnershipOwned
	if !removeMCP {
		restoreMCPRaw = ""
	}
	updated := applyCodexUnwireEdits(existing, restoreVal, removeMCP, featureRestore, restoreMCPRaw)

	if _, vErr := analyzeCodexTOML(updated); vErr != nil {
		return port.UnwireResult{}, fmt.Errorf("internal error: unwired codex config.toml failed validation: %w", vErr)
	}

	if err := writeAtomicWithPerm(realTarget, []byte(updated), perm); err != nil {
		return port.UnwireResult{}, err
	}
	if hasBackupFile {
		_ = os.Remove(bp)
	}
	s.removeWireState("codex")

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
}

type tomlLayout struct {
	hasBOM      bool
	lines       []string
	eol         string
	sections    []tomlSection
	assignments []tomlAssignment
}

func extractCodexMCPTableRaw(src string) string {
	doc := parseTomlLayout(src)
	mcpPath := []string{"mcp_servers", codexMCPServerName}
	var chunks []string
	for idx, sec := range doc.sections {
		if !sec.isArray && hasPathPrefix(sec.path, mcpPath) {
			end := doc.sectionBodyEnd(idx)
			chunks = append(chunks, strings.Join(doc.lines[sec.startLine:end+1], doc.eol))
		}
	}
	if len(chunks) > 0 {
		return strings.Join(chunks, doc.eol+doc.eol)
	}
	for _, a := range doc.assignments {
		if hasPathPrefix(a.fullPath, mcpPath) {
			chunks = append(chunks, strings.Join(doc.lines[a.startLine:a.endLine+1], doc.eol))
		}
	}
	return strings.Join(chunks, doc.eol)
}

func applyCodexWireEdits(src, binPath string, replaceForeignMCP bool) string {
	doc := parseTomlLayout(src)

	// 1. Set features.tui_extensions_statusline = true.
	doc.setKey([]string{"features"}, codexFeatureFlag, "true")

	// 2. Replace any existing tui.status_line_provider subtable/dotted keys and set inline table.
	doc.deleteSubtable([]string{"tui", "status_line_provider"})
	doc.deleteAssignmentsWithPrefix([]string{"tui", "status_line_provider"})
	provVal := fmt.Sprintf("{ server = %s, tool = %s }", tomlQuote(codexMCPServerName), tomlQuote(codexStatuslineTool))
	doc.setKey([]string{"tui"}, "status_line_provider", provVal)

	// 3. Upsert [mcp_servers.agent-hud] (clearing foreign url/keys when replacing a foreign MCP entry).
	mcpPath := []string{"mcp_servers", codexMCPServerName}
	if replaceForeignMCP {
		doc.deleteSubtable(mcpPath)
		doc.deleteAssignmentsWithPrefix(mcpPath)
	} else {
		doc.deleteAssignmentsOutsideSection(mcpPath)
	}
	doc.setKey(mcpPath, "command", tomlQuote(binPath))
	doc.setKey(mcpPath, "args", `["mcp"]`)
	// Remove explicit enabled = false so Codex loads the server.
	doc.deleteKeyExact([]string{"mcp_servers", codexMCPServerName, "enabled"})

	return doc.render()
}

func applyCodexUnwireEdits(src, restoreProviderVal string, removeMCP bool, featureRestore, restoreMCPRaw string) string {
	doc := parseTomlLayout(src)

	doc.deleteSubtable([]string{"tui", "status_line_provider"})
	doc.deleteAssignmentsWithPrefix([]string{"tui", "status_line_provider"})
	if restoreProviderVal != "" {
		doc.setKey([]string{"tui"}, "status_line_provider", restoreProviderVal)
	}

	switch featureRestore {
	case "false":
		doc.setKey([]string{"features"}, codexFeatureFlag, "false")
	case "absent":
		doc.deleteKeyExact([]string{"features", codexFeatureFlag})
	}

	if removeMCP {
		mcpPath := []string{"mcp_servers", codexMCPServerName}
		doc.deleteSubtable(mcpPath)
		doc.deleteAssignmentsWithPrefix(mcpPath)
		if strings.TrimSpace(restoreMCPRaw) != "" {
			norm := strings.ReplaceAll(strings.TrimRight(restoreMCPRaw, "\r\n"), "\r\n", "\n")
			restoreLines := strings.Split(norm, "\n")
			firstTrim := strings.TrimSpace(norm)
			if strings.HasPrefix(firstTrim, "[") {
				if len(doc.lines) > 0 && strings.TrimSpace(doc.lines[len(doc.lines)-1]) != "" {
					doc.lines = append(doc.lines, "")
				}
				doc.lines = append(doc.lines, restoreLines...)
			} else if strings.HasPrefix(firstTrim, "mcp_servers.") {
				// Top-level dotted assignment: place before the first table header so it stays at root.
				insertAt := len(doc.lines)
				if len(doc.sections) > 0 {
					insertAt = doc.sections[0].startLine
				}
				doc.lines = slices.Insert(doc.lines, insertAt, restoreLines...)
			} else {
				// Bare assignment from [mcp_servers] (e.g. `agent-hud = { url = "..." }`).
				secIdx := -1
				for i, sec := range doc.sections {
					if !sec.isArray && slices.Equal(sec.path, []string{"mcp_servers"}) {
						secIdx = i
						break
					}
				}
				if secIdx >= 0 {
					insertAt := doc.sectionBodyEnd(secIdx) + 1
					doc.lines = slices.Insert(doc.lines, insertAt, restoreLines...)
				} else {
					if len(doc.lines) > 0 && strings.TrimSpace(doc.lines[len(doc.lines)-1]) != "" {
						doc.lines = append(doc.lines, "")
					}
					doc.lines = append(doc.lines, "[mcp_servers]")
					doc.lines = append(doc.lines, restoreLines...)
				}
			}
			doc.rescan()
		}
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
	lastSiblingIdx := -1
	for idx, a := range d.assignments {
		if hasPathPrefix(a.fullPath, secPath) && !equalPath(a.section, secPath) {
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
	if len(d.lines) > 0 && strings.TrimSpace(d.lines[len(d.lines)-1]) != "" {
		d.lines = append(d.lines, "")
	}
	d.lines = append(d.lines, "["+formatTomlPath(secPath)+"]")
	d.lines = append(d.lines, formatTomlKey(key)+" = "+valueExpr)
	d.rescan()
}

// upsertInlineTableKey appends or updates key=valueExpr inside a single-line TOML inline table assignment.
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
	inner := strings.TrimSpace(line[openIdx+1 : closeIdx])
	entry := formatTomlKey(key) + " = " + valueExpr
	if inner == "" {
		return line[:openIdx+1] + " " + entry + " " + line[closeIdx:], true
	}
	return line[:closeIdx] + ", " + entry + " " + line[closeIdx:], true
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
