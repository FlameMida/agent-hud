package settings

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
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

// WithEmbeddedPiPackage injects the single-source embedded Pi package FS and binary version
// for offline standalone extraction into <DataDir>/pi-package/.
func WithEmbeddedPiPackage(fsys fs.FS, version string) Option {
	return func(s *JSONSettingsStore) {
		s.piPackageFS = fsys
		s.binaryVersion = strings.TrimSpace(version)
	}
}

// JSONSettingsStore manages transactional statusLine wiring for Claude Code, Agy CLI, Pi, and Codex.
type JSONSettingsStore struct {
	env           map[string]string
	piPackageFS   fs.FS
	binaryVersion string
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
	sp, err := s.settingsPath(h)
	if err != nil {
		return port.HostWireStatus{}, err
	}
	st := port.HostWireStatus{
		Host:         h,
		SettingsPath: sp,
		Detected:     s.detectHost(sp, hostBinaries(h)...),
		Ownership:    string(OwnershipNone),
	}
	var agyHooksOwn OwnershipState
	var agyHooksParseErr error
	if h == "claude" {
		st.HooksPath = sp
	} else if h == "agy" {
		if hp, hErr := s.AgyHooksPath(); hErr == nil {
			st.HooksPath = hp
			hOwn, hWired, iErr := s.inspectAgyHooks(hp)
			agyHooksOwn = hOwn
			agyHooksParseErr = iErr
			if iErr != nil {
				agyHooksOwn = OwnershipUnknown
				st.ForeignOwner = true
				st.Ownership = string(OwnershipUnknown)
				st.StatusMessage = fmt.Sprintf("invalid agy hooks.json: %v", iErr)
			} else {
				st.HooksWired = hWired
				if hOwn.IsBlockingConflict() {
					st.ForeignOwner = true
					st.Ownership = string(hOwn)
					st.StatusMessage = fmt.Sprintf("foreign or unknown agent-hud entry in %s", hp)
				}
			}
		}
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
	own, cmd := ClassifyStatusLineOwnership(h, doc["statusLine"])
	st.Command = cmd
	// Merge statusLine ownership with agy hooks ownership using strict conflict precedence:
	// foreign > unknown > owned > none.
	mergedOwn := mergeOwnershipPrecedence(own, agyHooksOwn)
	st.Ownership = string(mergedOwn)
	if mergedOwn.IsBlockingConflict() {
		st.ForeignOwner = true
		st.Wired = false
		if agyHooksParseErr != nil && st.StatusMessage == "" {
			st.StatusMessage = fmt.Sprintf("invalid agy hooks.json: %v", agyHooksParseErr)
		}
	} else if own == OwnershipOwned {
		st.Wired = true
	}
	if h == "claude" {
		st.HooksWired = isClaudeHooksWired(doc)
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
	var origSettingsBytes []byte
	hadOrigSettings := false
	if raw, rErr := os.ReadFile(realTarget); rErr == nil {
		origSettingsBytes = raw
		hadOrigSettings = true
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
	slOwn, _ := ClassifyStatusLineOwnership(h, existingSL)

	// Pre-check Agy hooks.json ownership before writing either file.
	var agyHooksPath, realAgyHooks string
	var agyHooksPerm os.FileMode
	var agyHooksDoc map[string]json.RawMessage
	var agyHooksOrigBytes []byte
	var hadAgyHooksFile bool
	var agyHooksOwn OwnershipState
	var agyExistingHooksEntry json.RawMessage
	var unlockAgyHooks func()

	if h == "agy" {
		agyHooksPath, err = s.AgyHooksPath()
		if err != nil {
			return port.WireResult{}, err
		}
		realAgyHooks, agyHooksPerm, err = resolveTargetAndPerm(agyHooksPath)
		if err != nil {
			return port.WireResult{}, err
		}
		// Acquire hooks.json lock BEFORE reading original bytes and evaluating ownership
		// (consistent lock order: settings.json.lock -> hooks.json.lock).
		unlockAgyHooks, err = paths.AcquireFileLock(realAgyHooks+".lock", lockStaleAge, 200*time.Millisecond)
		if err != nil {
			return port.WireResult{}, fmt.Errorf("lock %s: %w", realAgyHooks, err)
		}
		defer unlockAgyHooks()

		agyHooksDoc = make(map[string]json.RawMessage)
		if hRaw, hErr := os.ReadFile(realAgyHooks); hErr == nil {
			agyHooksOrigBytes = hRaw
			hadAgyHooksFile = true
			if len(strings.TrimSpace(string(hRaw))) > 0 {
				parsedHooks, pErr := parseSettingsObject(hRaw)
				if pErr != nil {
					return port.WireResult{}, fmt.Errorf("parse %s: %w", agyHooksPath, pErr)
				}
				agyHooksDoc = parsedHooks
			}
		} else if !errors.Is(hErr, os.ErrNotExist) {
			return port.WireResult{}, hErr
		}
		agyExistingHooksEntry = agyHooksDoc["agent-hud"]
		agyHooksOwn, _ = classifyAgyHooksEntry(agyExistingHooksEntry)
	}

	if slOwn.IsBlockingConflict() && !replace {
		return port.WireResult{}, port.ErrForeignStatusLine
	}
	if h == "agy" && agyHooksOwn.IsBlockingConflict() && !replace {
		return port.WireResult{}, port.ErrForeignStatusLine
	}

	replaced := false
	backupPath := ""
	createdFreshBackup := false
	if slOwn.IsBlockingConflict() {
		backupPath = s.backupPath(h)
		_, hadBackup := os.Stat(backupPath)
		if err := writeBackup(backupPath, statusLineBackup{
			Host:        h,
			BackedUpAt:  currentTimeRFC3339(),
			HadPrevious: hasSL,
			Previous:    existingSL,
		}); err != nil {
			return port.WireResult{}, fmt.Errorf("backup previous statusLine: %w", err)
		}
		createdFreshBackup = errors.Is(hadBackup, os.ErrNotExist)
		replaced = true
	}

	agyHooksBackupPath := ""
	createdFreshAgyHooksBackup := false
	if h == "agy" && agyHooksOwn.IsBlockingConflict() {
		agyHooksBackupPath = s.agyHooksBackupPath()
		_, hadHB := os.Stat(agyHooksBackupPath)
		if err := writeAgyHooksBackup(agyHooksBackupPath, agyHooksBackup{
			Host:        "agy",
			BackedUpAt:  currentTimeRFC3339(),
			HadPrevious: true,
			Previous:    agyExistingHooksEntry,
		}); err != nil {
			if createdFreshBackup && backupPath != "" {
				_ = os.Remove(backupPath)
			}
			return port.WireResult{}, fmt.Errorf("backup previous agy hooks: %w", err)
		}
		createdFreshAgyHooksBackup = errors.Is(hadHB, os.ErrNotExist)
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

	if h == "claude" {
		if err := upsertClaudeHooks(doc, binaryPath); err != nil {
			if createdFreshBackup && backupPath != "" {
				_ = os.Remove(backupPath)
			}
			return port.WireResult{}, err
		}
	}

	outBytes, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return port.WireResult{}, err
	}
	outBytes = append(outBytes, '\n')

	if err := writeAtomicWithPerm(realTarget, outBytes, perm); err != nil {
		if createdFreshBackup && backupPath != "" {
			_ = os.Remove(backupPath)
		}
		if createdFreshAgyHooksBackup && agyHooksBackupPath != "" {
			_ = os.Remove(agyHooksBackupPath)
		}
		return port.WireResult{}, err
	}

	var agyHooksOut []byte
	if h == "agy" {
		cleanupAgyRollback := func() {
			rollbackFileBytes(realTarget, hadOrigSettings, origSettingsBytes, perm)
			if createdFreshBackup && backupPath != "" {
				_ = os.Remove(backupPath)
			}
			if createdFreshAgyHooksBackup && agyHooksBackupPath != "" {
				_ = os.Remove(agyHooksBackupPath)
			}
		}

		entry, mErr := buildAgyHooksEntry(binaryPath)
		if mErr != nil {
			cleanupAgyRollback()
			return port.WireResult{}, mErr
		}
		agyHooksDoc["agent-hud"] = entry
		agyHooksOut, err = json.MarshalIndent(agyHooksDoc, "", "  ")
		if err != nil {
			cleanupAgyRollback()
			return port.WireResult{}, err
		}
		agyHooksOut = append(agyHooksOut, '\n')
		if wErr := writeAtomicWithPerm(realAgyHooks, agyHooksOut, agyHooksPerm); wErr != nil {
			cleanupAgyRollback()
			return port.WireResult{}, wErr
		}
	}

	hooksPathRec := sp
	digest := sha256HexBytes(outBytes)
	if h == "agy" {
		hooksPathRec = agyHooksPath
		digest = sha256HexBytes(outBytes, agyHooksOut)
	}
	if wsErr := s.writeWireState(WireStateRecord{
		Host:           h,
		BinaryPath:     binaryPath,
		SettingsPath:   sp,
		StatusLineCmd:  cmdStr,
		HooksPath:      hooksPathRec,
		HooksInstalled: true,
		ContentSHA256:  digest,
	}); wsErr != nil {
		rollbackFileBytes(realTarget, hadOrigSettings, origSettingsBytes, perm)
		if h == "agy" {
			rollbackFileBytes(realAgyHooks, hadAgyHooksFile, agyHooksOrigBytes, agyHooksPerm)
		}
		if createdFreshBackup && backupPath != "" {
			_ = os.Remove(backupPath)
		}
		if createdFreshAgyHooksBackup && agyHooksBackupPath != "" {
			_ = os.Remove(agyHooksBackupPath)
		}
		return port.WireResult{}, fmt.Errorf("write wire-state for %s: %w", h, wsErr)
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

	// Real-time ownership guard MUST execute before restoring any stale backup or removing hooks.
	slOwn, _ := ClassifyStatusLineOwnership(h, doc["statusLine"])
	if slOwn.IsBlockingConflict() {
		return port.UnwireResult{}, port.ErrForeignStatusLine
	}

	if h == "claude" {
		_ = removeClaudeHooks(doc)
	}

	restoredBackup := false
	restoredCmd := ""
	bp := s.backupPath(h)
	backupRaw, bErr := os.ReadFile(bp)
	if bErr == nil {
		var b statusLineBackup
		if uErr := json.Unmarshal(backupRaw, &b); uErr == nil && b.HadPrevious && len(b.Previous) > 0 {
			doc["statusLine"] = b.Previous
			restoredBackup = true
			restoredCmd = extractStatusLineCommand(b.Previous)
		}
	}
	if !restoredBackup {
		delete(doc, "statusLine")
	}

	outBytes, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return port.UnwireResult{}, err
	}
	outBytes = append(outBytes, '\n')
	if err := writeAtomicWithPerm(realTarget, outBytes, perm); err != nil {
		return port.UnwireResult{}, err
	}
	if restoredBackup {
		_ = os.Remove(bp)
	}

	if h == "agy" {
		if hp, hErr := s.AgyHooksPath(); hErr == nil {
			_ = s.unwireAgyHooks(hp)
		}
	}
	s.removeWireState(h)

	return port.UnwireResult{
		Host:            h,
		SettingsPath:    sp,
		RestoredBackup:  restoredBackup,
		RestoredCommand: restoredCmd,
	}, nil
}

func (s *JSONSettingsStore) unwireAgyHooks(hooksPath string) error {
	realHooks, hooksPerm, err := resolveTargetAndPerm(hooksPath)
	if err != nil {
		return err
	}
	unlock, err := paths.AcquireFileLock(realHooks+".lock", lockStaleAge, 200*time.Millisecond)
	if err != nil {
		return err
	}
	defer unlock()

	raw, err := os.ReadFile(realHooks)
	if err != nil {
		return nil
	}
	if len(strings.TrimSpace(string(raw))) == 0 {
		return nil
	}
	doc, err := parseSettingsObject(raw)
	if err != nil {
		return err
	}
	own, _ := classifyAgyHooksEntry(doc["agent-hud"])
	if own != OwnershipOwned {
		// Never touch foreign/unknown "agent-hud" hooks key on unwire.
		return nil
	}

	hbPath := s.agyHooksBackupPath()
	restoredHooks := false
	if bRaw, bErr := os.ReadFile(hbPath); bErr == nil {
		var hb agyHooksBackup
		if json.Unmarshal(bRaw, &hb) == nil && hb.HadPrevious && len(hb.Previous) > 0 {
			doc["agent-hud"] = hb.Previous
			restoredHooks = true
		}
	}
	if !restoredHooks {
		delete(doc, "agent-hud")
	}

	outBytes, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	outBytes = append(outBytes, '\n')
	if err := writeAtomicWithPerm(realHooks, outBytes, hooksPerm); err != nil {
		return err
	}
	if restoredHooks {
		_ = os.Remove(hbPath)
	}
	return nil
}

func hostBinaries(host string) []string {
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

func ownershipRank(o OwnershipState) int {
	switch o {
	case OwnershipForeign:
		return 3
	case OwnershipUnknown:
		return 2
	case OwnershipOwned:
		return 1
	default:
		return 0
	}
}

func mergeOwnershipPrecedence(a, b OwnershipState) OwnershipState {
	if ownershipRank(b) > ownershipRank(a) {
		return b
	}
	if a == "" {
		return OwnershipNone
	}
	return a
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
	if err := os.MkdirAll(dir, 0o700); err != nil {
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
			_ = os.Remove(tmpName)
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
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}
