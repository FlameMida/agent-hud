package settings

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/paths"
	"github.com/FlameMida/agent-hud/internal/port"
)

const lockStaleAge = 2 * time.Second

// Option configures JSONSettingsStore.
type Option func(*JSONSettingsStore)

// WithEnv overrides environment variable lookups (HOME, USERPROFILE, XDG_DATA_HOME, CLAUDE_CONFIG_DIR, etc.).
func WithEnv(env map[string]string) Option {
	return func(s *JSONSettingsStore) { s.env = env }
}

// JSONSettingsStore manages transactional statusLine wiring for Claude Code and Agy CLI.
type JSONSettingsStore struct {
	env map[string]string
}

// NewJSONSettingsStore creates a JSONSettingsStore with optional environment overrides.
func NewJSONSettingsStore(opts ...Option) *JSONSettingsStore {
	s := &JSONSettingsStore{}
	for _, opt := range opts {
		if opt != nil {
			opt(s)
		}
	}
	return s
}

type statusLineBackup struct {
	Host        string          `json:"host"`
	BackedUpAt  string          `json:"backedUpAt"`
	HadPrevious bool            `json:"hadPrevious"`
	Previous    json.RawMessage `json:"previous,omitempty"`
}

func (s *JSONSettingsStore) envVal(k string) string {
	if s.env != nil {
		return s.env[k]
	}
	return os.Getenv(k)
}

func (s *JSONSettingsStore) settingsPath(host string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(host)) {
	case "claude":
		if dir := s.envVal("CLAUDE_CONFIG_DIR"); dir != "" {
			return filepath.Join(dir, "settings.json"), nil
		}
		home := paths.HomeDir(s.env)
		if home == "" {
			return "", fmt.Errorf("cannot resolve HOME/USERPROFILE for claude settings.json")
		}
		return filepath.Join(home, ".claude", "settings.json"), nil

	case "agy":
		if dir := s.envVal("ANTIGRAVITY_CLI_CONFIG_DIR"); dir != "" {
			return filepath.Join(dir, "settings.json"), nil
		}
		if dir := s.envVal("AGY_CONFIG_DIR"); dir != "" {
			return filepath.Join(dir, "settings.json"), nil
		}
		home := paths.HomeDir(s.env)
		if home == "" {
			return "", fmt.Errorf("cannot resolve HOME/USERPROFILE for agy settings.json")
		}
		return filepath.Join(home, ".gemini", "antigravity-cli", "settings.json"), nil

	default:
		return "", fmt.Errorf("unsupported host %q (expected claude or agy)", host)
	}
}

func (s *JSONSettingsStore) backupPath(host string) string {
	return filepath.Join(paths.DataDir(s.env), "backups", strings.ToLower(host)+"-statusline.json")
}

// Inspect inspects a host's settings file without mutating it.
func (s *JSONSettingsStore) Inspect(host string) (port.HostWireStatus, error) {
	h := strings.ToLower(strings.TrimSpace(host))
	if h == "pi" {
		return s.inspectPi()
	}
	if h == "codex" {
		return s.inspectCodex()
	}
	if ch, ok := commandHosts[h]; ok {
		return s.inspectCommandHost(ch)
	}
	sp, err := s.settingsPath(h)
	if err != nil {
		return port.HostWireStatus{}, err
	}
	st := port.HostWireStatus{
		Host:         h,
		SettingsPath: sp,
		Detected:     s.detectHost(sp, hostBinaries(h)...),
	}
	if _, bErr := os.Stat(s.backupPath(h)); bErr == nil {
		st.BackupExists = true
	}

	raw, err := os.ReadFile(sp)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return st, nil
		}
		return st, err
	}
	doc, err := parseSettingsObject(raw)
	if err != nil {
		return st, err
	}
	cmd := extractStatusLineCommand(doc["statusLine"])
	st.Command = cmd
	if cmd != "" {
		if isAgentHUDCommand(cmd) {
			st.Wired = true
		} else {
			st.ForeignOwner = true
		}
	}
	return st, nil
}

// Wire atomically configures statusLine for host, checking ownership, preserving symlinks and 0600 mode,
// and backing up any replaced third-party statusLine with rollback if writing settings.json fails.
func (s *JSONSettingsStore) Wire(host string, binaryPath string, replace bool) (port.WireResult, error) {
	return s.WireWithOptions(host, binaryPath, port.WireOptions{Replace: replace})
}

// WireWithOptions configures host integration with optional Pi package directory resolution.
func (s *JSONSettingsStore) WireWithOptions(host string, binaryPath string, opts port.WireOptions) (port.WireResult, error) {
	h := strings.ToLower(strings.TrimSpace(host))
	if h == "pi" {
		return s.wirePi(binaryPath, opts)
	}
	if h == "codex" {
		return s.wireCodex(binaryPath, opts)
	}
	if ch, ok := commandHosts[h]; ok {
		return s.wireCommandHost(ch, binaryPath, opts)
	}
	replace := opts.Replace
	sp, err := s.settingsPath(h)
	if err != nil {
		return port.WireResult{}, err
	}
	if strings.TrimSpace(binaryPath) == "" {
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

	doc := make(map[string]json.RawMessage)
	if raw, rErr := os.ReadFile(realTarget); rErr == nil {
		if len(strings.TrimSpace(string(raw))) > 0 {
			parsed, pErr := parseSettingsObject(raw)
			if pErr != nil {
				return port.WireResult{}, fmt.Errorf("parse %s: %w", sp, pErr)
			}
			doc = parsed
		}
	} else if !errors.Is(rErr, os.ErrNotExist) {
		return port.WireResult{}, rErr
	}

	existingSL, hasSL := doc["statusLine"]
	existingCmd := extractStatusLineCommand(existingSL)

	replaced := false
	backupPath := ""
	createdFreshBackup := false
	if existingCmd != "" && !isAgentHUDCommand(existingCmd) {
		if !replace {
			return port.WireResult{}, port.ErrForeignStatusLine
		}
		backupPath = s.backupPath(h)
		_, hadBackup := os.Stat(backupPath)
		if err := writeBackup(backupPath, statusLineBackup{
			Host:        h,
			BackedUpAt:  time.Now().UTC().Format(time.RFC3339),
			HadPrevious: hasSL,
			Previous:    existingSL,
		}); err != nil {
			return port.WireResult{}, fmt.Errorf("backup previous statusLine: %w", err)
		}
		createdFreshBackup = errors.Is(hadBackup, os.ErrNotExist)
		replaced = true
	}

	cmdStr := formatRenderCommand(binaryPath, h)
	var newSL map[string]any
	if h == "agy" {
		newSL = map[string]any{
			"type":               "command",
			"command":            cmdStr,
			"enabled":            true,
			"stack_with_default": false,
		}
	} else {
		newSL = map[string]any{
			"type":    "command",
			"command": cmdStr,
		}
	}
	encodedSL, err := json.Marshal(newSL)
	if err != nil {
		return port.WireResult{}, err
	}
	doc["statusLine"] = encodedSL

	outBytes, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return port.WireResult{}, err
	}
	outBytes = append(outBytes, '\n')

	if err := writeAtomicWithPerm(realTarget, outBytes, perm); err != nil {
		if createdFreshBackup && backupPath != "" {
			_ = os.Remove(backupPath)
		}
		return port.WireResult{}, err
	}

	return port.WireResult{
		Host:         h,
		SettingsPath: sp,
		Command:      cmdStr,
		BackupPath:   backupPath,
		Replaced:     replaced,
	}, nil
}

// Unwire verifies current statusLine ownership BEFORE restoring backup or deleting statusLine,
// guaranteeing that a third-party statusLine configured after wiring is never overwritten.
func (s *JSONSettingsStore) Unwire(host string) (port.UnwireResult, error) {
	h := strings.ToLower(strings.TrimSpace(host))
	if h == "pi" {
		return s.unwirePi()
	}
	if h == "codex" {
		return s.unwireCodex()
	}
	if ch, ok := commandHosts[h]; ok {
		return s.unwireCommandHost(ch)
	}
	sp, err := s.settingsPath(h)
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
			return port.UnwireResult{Host: h, SettingsPath: sp}, nil
		}
		return port.UnwireResult{}, err
	}
	doc, err := parseSettingsObject(raw)
	if err != nil {
		return port.UnwireResult{}, fmt.Errorf("parse %s: %w", sp, err)
	}

	// Ownership guard MUST execute before restoring any stale backup.
	existingCmd := extractStatusLineCommand(doc["statusLine"])
	if existingCmd != "" && !isAgentHUDCommand(existingCmd) {
		return port.UnwireResult{}, port.ErrForeignStatusLine
	}

	bp := s.backupPath(h)
	backupRaw, bErr := os.ReadFile(bp)
	if bErr == nil {
		var b statusLineBackup
		if uErr := json.Unmarshal(backupRaw, &b); uErr == nil && b.HadPrevious && len(b.Previous) > 0 {
			doc["statusLine"] = b.Previous
			outBytes, mErr := json.MarshalIndent(doc, "", "  ")
			if mErr != nil {
				return port.UnwireResult{}, mErr
			}
			outBytes = append(outBytes, '\n')
			if wErr := writeAtomicWithPerm(realTarget, outBytes, perm); wErr != nil {
				return port.UnwireResult{}, wErr
			}
			_ = os.Remove(bp)
			return port.UnwireResult{
				Host:            h,
				SettingsPath:    sp,
				RestoredBackup:  true,
				RestoredCommand: extractStatusLineCommand(b.Previous),
			}, nil
		}
	}

	delete(doc, "statusLine")
	outBytes, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return port.UnwireResult{}, err
	}
	outBytes = append(outBytes, '\n')
	if err := writeAtomicWithPerm(realTarget, outBytes, perm); err != nil {
		return port.UnwireResult{}, err
	}
	return port.UnwireResult{
		Host:         h,
		SettingsPath: sp,
	}, nil
}

func hostBinaries(host string) []string {
	if ch, ok := commandHosts[host]; ok {
		return ch.binaries
	}
	switch host {
	case "claude":
		return []string{"claude"}
	case "agy":
		return []string{"agy", "antigravity"}
	case "pi":
		return []string{"pi"}
	case "codex":
		return []string{"codex"}
	default:
		return nil
	}
}

func (s *JSONSettingsStore) detectHost(settingsPath string, binaries ...string) bool {
	if settingsPath != "" {
		if _, err := os.Stat(settingsPath); err == nil {
			return true
		}
		if dir := filepath.Dir(settingsPath); dir != "" && dir != "." {
			if info, err := os.Stat(dir); err == nil && info.IsDir() {
				return true
			}
		}
	}
	return s.hasBinaryInPath(binaries...)
}

func (s *JSONSettingsStore) hasBinaryInPath(names ...string) bool {
	pathEnv := s.envVal("PATH")
	if strings.TrimSpace(pathEnv) == "" || len(names) == 0 {
		return false
	}
	exts := []string{""}
	if runtime.GOOS == "windows" {
		exts = []string{"", ".exe", ".cmd", ".bat"}
	}
	for _, dir := range filepath.SplitList(pathEnv) {
		if strings.TrimSpace(dir) == "" {
			continue
		}
		for _, name := range names {
			for _, ext := range exts {
				cand := filepath.Join(dir, name+ext)
				info, err := os.Stat(cand)
				if err != nil || info.IsDir() {
					continue
				}
				if runtime.GOOS == "windows" || info.Mode().Perm()&0o111 != 0 {
					return true
				}
			}
		}
	}
	return false
}

func formatRenderCommand(binaryPath, host string) string {
	bin := strings.TrimSpace(binaryPath)
	if runtime.GOOS == "windows" {
		if strings.ContainsAny(bin, " \t&()^") {
			return fmt.Sprintf(`"%s" render --host %s`, bin, host)
		}
		return fmt.Sprintf("%s render --host %s", bin, host)
	}
	if strings.ContainsAny(bin, " \t'\"$&()|;<>?*") {
		escaped := "'" + strings.ReplaceAll(bin, "'", `'\''`) + "'"
		return fmt.Sprintf("%s render --host %s", escaped, host)
	}
	return fmt.Sprintf("%s render --host %s", bin, host)
}

// isAgentHUDCommand reports whether cmd runs the agent-hud program. The program is what counts,
// spelled as a whole name: agent-hud, or agent-hud.exe on Windows, bare, as a path, or quoted or
// escaped the way formatRenderCommand spells it, on its own or behind a launcher (npx agent-hud …,
// sudo agent-hud …, FOO=bar agent-hud …). A command that merely contains the letters as part of a
// longer name is somebody else's: a plug-in under /opt/agent-hud-plugins/, a script called
// agent-hud-statusline.js, a program that lives in a directory named agent-hud, an agent-hudify.
// Such a line is protected like any third party's: wire refuses it without --replace and backs it
// up with it, and unwire brings it back. It used to be taken for agent-hud's own, was overwritten
// without a backup and was deleted by unwire.
func isAgentHUDCommand(cmd string) bool {
	const name = "agent-hud"
	low := strings.ToLower(cmd)
	for from := 0; from < len(low); {
		i := strings.Index(low[from:], name)
		if i < 0 {
			return false
		}
		i += from
		from = i + 1
		end := i + len(name)
		if strings.HasPrefix(low[end:], ".exe") {
			end += len(".exe")
		}
		if (i == 0 || beforeName(low[i-1])) && (end == len(low) || afterName(low[end])) {
			return true
		}
	}
	return false
}

// beforeName reports whether c may stand in front of a program name: whitespace, a quote, a path
// separator or a shell operator.
func beforeName(c byte) bool {
	return strings.IndexByte(" \t\r\n\f\v/\\'\"`;|&(", c) >= 0
}

// afterName reports whether c may stand behind a program name: whitespace, a quote, a shell
// operator or the @ of a package version (npx agent-hud@1.2.3). A path separator is not one: a
// program that lives in a directory called agent-hud (…/agent-hud/bin/other) is another program.
func afterName(c byte) bool {
	return strings.IndexByte(" \t\r\n\f\v'\"`;|&)@", c) >= 0
}

func extractStatusLineCommand(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return strings.TrimSpace(s)
	}
	var obj struct {
		Command string `json:"command"`
	}
	if json.Unmarshal(raw, &obj) == nil {
		return strings.TrimSpace(obj.Command)
	}
	return ""
}

func parseSettingsObject(raw []byte) (map[string]json.RawMessage, error) {
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, err
	}
	if doc == nil {
		doc = make(map[string]json.RawMessage)
	}
	return doc, nil
}

func resolveTargetAndPerm(path string) (string, os.FileMode, error) {
	perm := os.FileMode(0o600)
	if _, err := os.Lstat(path); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return path, perm, nil
		}
		return "", 0, err
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return path, perm, nil
	}
	if fi, sErr := os.Stat(resolved); sErr == nil {
		if p := fi.Mode().Perm(); p != 0 {
			perm = p
		}
	}
	return resolved, perm, nil
}

func writeBackup(path string, b statusLineBackup) error {
	encoded, err := json.MarshalIndent(b, "", "  ")
	if err != nil {
		return err
	}
	encoded = append(encoded, '\n')
	return writeAtomicWithPerm(path, encoded, 0o600)
}

func writeAtomicWithPerm(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil { // #nosec G703 -- the directory of the user's own settings or backup file, which agent-hud edits by design
		return err
	}
	tmp, err := os.CreateTemp(dir, ".agent-hud-settings-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName) // #nosec G703 -- the temporary file this function created a moment ago
		}
	}()

	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil { // #nosec G703 -- the user's own settings or backup file, which agent-hud edits by design
		return err
	}
	cleanup = false
	return nil
}
