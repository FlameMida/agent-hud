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

// WithWriteAtomicHook injects a deterministic cross-platform write failure interceptor for tests.
func WithWriteAtomicHook(fn func(target string, data []byte) error) Option {
	return func(s *JSONSettingsStore) {
		s.writeAtomicHook = fn
	}
}

// JSONSettingsStore manages transactional statusLine wiring for Claude Code, Agy CLI, Pi, and Codex.
type JSONSettingsStore struct {
	env             map[string]string
	piPackageFS     fs.FS
	binaryVersion   string
	writeAtomicHook func(target string, data []byte) error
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
	var agyHooksRawEntry json.RawMessage
	var agyHooksRawFile []byte
	if h == "claude" {
		st.HooksPath = sp
	} else if h == "agy" {
		if hp, hErr := s.AgyHooksPath(); hErr == nil {
			st.HooksPath = hp
			if rawH, rErr := os.ReadFile(hp); rErr == nil {
				agyHooksRawFile = rawH
				if hDoc, pErr := parseSettingsObject(rawH); pErr == nil {
					agyHooksRawEntry = hDoc["agent-hud"]
				}
			}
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
			st.ConflictDigest = claudeAgyConflictDigest(h, nil, agyHooksRawEntry, agyHooksParseErr, agyHooksRawFile)
			s.enrichInspectStatus(&st, false)
			return st, nil
		}
		return st, err
	}
	doc, err := parseSettingsObject(raw)
	if err != nil {
		return st, err
	}
	st.ConflictDigest = claudeAgyConflictDigest(h, doc["statusLine"], agyHooksRawEntry, agyHooksParseErr, agyHooksRawFile)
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
	s.enrichInspectStatus(&st, false)
	return st, nil
}

func claudeAgyConflictDigest(host string, statusLineRaw, agyHooksEntry json.RawMessage, agyHooksErr error, agyHooksRawFile []byte) string {
	payload := map[string]any{
		"statusLine": normalizeRawJSONValue(statusLineRaw),
	}
	if host == "agy" {
		if agyHooksErr != nil {
			payload["hooksInvalid"] = string(agyHooksRawFile)
		} else {
			payload["hooks"] = normalizeRawJSONValue(agyHooksEntry)
		}
	}
	return computeConflictDigest(payload)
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
	unlockData, err := s.acquireDataSharedLock()
	if err != nil {
		return port.WireResult{}, err
	}
	defer unlockData()

	if err := s.checkHostCanonicalCollisions(h); err != nil {
		return port.WireResult{}, err
	}

	replace := opts.Replace
	sp, err := s.settingsPath(h)
	if err != nil {
		return port.WireResult{}, err
	}
	if strings.TrimSpace(binaryPath) == "" {
		return port.WireResult{}, fmt.Errorf("binary path cannot be empty")
	}

	realTarget, perm, err := resolveCanonicalTargetAndPerm(sp)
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
		realAgyHooks, agyHooksPerm, err = resolveCanonicalTargetAndPerm(agyHooksPath)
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

	if opts.RequireConflictDigestMatch {
		liveDigest := claudeAgyConflictDigest(h, existingSL, agyExistingHooksEntry, nil, nil)
		if liveDigest != opts.ExpectedConflictDigest {
			return port.WireResult{}, port.ErrForeignStatusLine
		}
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
		if err := s.writeBackup(backupPath, statusLineBackup{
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
		if err := s.writeAgyHooksBackup(agyHooksBackupPath, agyHooksBackup{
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

	if err := s.writeAtomic(realTarget, outBytes, perm); err != nil {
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
		if wErr := s.writeAtomic(realAgyHooks, agyHooksOut, agyHooksPerm); wErr != nil {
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
	if wsErr := s.mergeWireState(h, func(rec *WireStateRecord) {
		rec.BinaryPath = binaryPath
		rec.SettingsPath = sp
		rec.StatusLineCmd = cmdStr
		rec.HooksPath = hooksPathRec
		rec.HooksInstalled = true
		rec.ContentSHA256 = digest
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

	// Non-fatal conservative managed SKILL.md synchronization (never rolls back primary wire).
	skillRes := s.syncManagedSkillLocked(h, opts.SkipSkill, false)

	return port.WireResult{
		Host:         h,
		SettingsPath: sp,
		Command:      cmdStr,
		BackupPath:   backupPath,
		Replaced:     replaced,
		SkillPath:    skillRes.Path,
		SkillStatus:  skillRes.Status,
		SkillError:   skillRes.Error,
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
	unlockData, err := s.acquireDataSharedLock()
	if err != nil {
		return port.UnwireResult{}, err
	}
	defer unlockData()

	if err := s.checkHostCanonicalCollisions(h); err != nil {
		return port.UnwireResult{}, err
	}

	sp, err := s.settingsPath(h)
	if err != nil {
		return port.UnwireResult{}, err
	}

	realTarget, perm, err := resolveCanonicalTargetAndPerm(sp)
	if err != nil {
		return port.UnwireResult{}, err
	}
	unlock, err := paths.AcquireFileLock(realTarget+".lock", lockStaleAge, 200*time.Millisecond)
	if err != nil {
		return port.UnwireResult{}, fmt.Errorf("lock %s: %w", realTarget, err)
	}
	defer unlock()

	var hp, realHooks string
	var hooksPerm os.FileMode
	if h == "agy" {
		hp, err = s.AgyHooksPath()
		if err != nil {
			return port.UnwireResult{}, err
		}
		realHooks, hooksPerm, err = resolveCanonicalTargetAndPerm(hp)
		if err != nil {
			return port.UnwireResult{}, err
		}
		unlockHooks, lErr := paths.AcquireFileLock(realHooks+".lock", lockStaleAge, 200*time.Millisecond)
		if lErr != nil {
			return port.UnwireResult{}, fmt.Errorf("lock %s: %w", realHooks, lErr)
		}
		defer unlockHooks()
	}

	return s.execUnwireClaudeAgy(h, sp, realTarget, perm, hp, realHooks, hooksPerm, false, true, true, nil)
}

func (s *JSONSettingsStore) execUnwireClaudeAgy(
	h, sp, realTarget string,
	perm os.FileMode,
	hp, realHooks string,
	hooksPerm os.FileMode,
	allowPartialForeign bool,
	settingsLocked, hooksLocked bool,
	uRes *port.HostUninstallResult,
) (port.UnwireResult, error) {
	pinned := allowPartialForeign
	writeFn := s.writeAtomic
	if pinned {
		writeFn = s.writeAtomicPinned
	}

	// Read both primary settings and (for Agy) hooks.json + backups BEFORE committing either file.
	rawSettings, rErr := os.ReadFile(realTarget)
	settingsExists := rErr == nil
	if rErr != nil && !errors.Is(rErr, os.ErrNotExist) {
		return port.UnwireResult{}, rErr
	}
	if settingsExists && !settingsLocked {
		return port.UnwireResult{}, fmt.Errorf("lock %s: target appeared concurrently; retry", realTarget)
	}

	var doc map[string]json.RawMessage
	slOwn := OwnershipNone
	if settingsExists && len(strings.TrimSpace(string(rawSettings))) > 0 {
		parsed, pErr := parseSettingsObject(rawSettings)
		if pErr != nil {
			return port.UnwireResult{}, fmt.Errorf("parse %s: %w", sp, pErr)
		}
		doc = parsed
		slOwn, _ = ClassifyStatusLineOwnership(h, doc["statusLine"])
	}

	if slOwn.IsBlockingConflict() && !allowPartialForeign {
		return port.UnwireResult{}, port.ErrForeignStatusLine
	}

	bp := s.backupPath(h)
	backupRaw, bErr := os.ReadFile(bp)
	if bErr != nil && !errors.Is(bErr, os.ErrNotExist) {
		return port.UnwireResult{}, bErr
	}
	hasSLBackupFile := bErr == nil

	var agyHooksDoc map[string]json.RawMessage
	agyHooksOwn := OwnershipNone
	var hbPath string
	var hbRaw []byte
	var hasHBFile bool
	if h == "agy" {
		rawH, hrErr := os.ReadFile(realHooks)
		if hrErr != nil && !errors.Is(hrErr, os.ErrNotExist) {
			return port.UnwireResult{}, fmt.Errorf("read %s: %w", hp, hrErr)
		}
		if hrErr == nil && !hooksLocked {
			return port.UnwireResult{}, fmt.Errorf("lock %s: target appeared concurrently; retry", realHooks)
		}
		if hrErr == nil && len(strings.TrimSpace(string(rawH))) > 0 {
			parsedH, pErr := parseSettingsObject(rawH)
			if pErr != nil {
				return port.UnwireResult{}, fmt.Errorf("parse %s: %w", hp, pErr)
			}
			agyHooksDoc = parsedH
			agyHooksOwn, _ = classifyAgyHooksEntry(agyHooksDoc["agent-hud"])
		}
		hbPath = s.agyHooksBackupPath()
		rawHB, hbErr := os.ReadFile(hbPath)
		if hbErr != nil && !errors.Is(hbErr, os.ErrNotExist) {
			return port.UnwireResult{}, hbErr
		}
		hasHBFile = hbErr == nil
		hbRaw = rawHB
	}

	didWork := false
	restoredBackup := false
	restoredCmd := ""
	wroteSettings := false

	if settingsExists && doc != nil {
		settingsChanged := false
		if slOwn.IsBlockingConflict() {
			if uRes != nil {
				uRes.PreservedForeignSlots = appendUnique(uRes.PreservedForeignSlots, "statusLine")
				if hasSLBackupFile {
					uRes.RemainingBackups = appendUnique(uRes.RemainingBackups, bp)
				}
			}
		} else if slOwn == OwnershipOwned || hasSLBackupFile {
			if hasSLBackupFile {
				var b statusLineBackup
				if uErr := json.Unmarshal(backupRaw, &b); uErr == nil && b.HadPrevious && len(b.Previous) > 0 {
					doc["statusLine"] = b.Previous
					restoredBackup = true
					restoredCmd = extractStatusLineCommand(b.Previous)
					settingsChanged = true
				}
			}
			if !restoredBackup && slOwn == OwnershipOwned {
				delete(doc, "statusLine")
				settingsChanged = true
			}
		}

		if h == "claude" && len(collectOwnedClaudeHookBinaries(doc)) > 0 {
			if err := removeClaudeHooks(doc); err != nil {
				return port.UnwireResult{}, err
			}
			settingsChanged = true
		}

		if settingsChanged {
			outBytes, mErr := json.MarshalIndent(doc, "", "  ")
			if mErr != nil {
				return port.UnwireResult{}, mErr
			}
			outBytes = append(outBytes, '\n')
			if wErr := writeFn(realTarget, outBytes, perm); wErr != nil {
				return port.UnwireResult{}, wErr
			}
			wroteSettings = true
			didWork = true
			if uRes != nil {
				uRes.AffectedPaths = appendUnique(uRes.AffectedPaths, sp)
			}
		}
	}

	restoredHooks := false
	if h == "agy" {
		if agyHooksOwn.IsBlockingConflict() {
			if uRes != nil {
				uRes.PreservedForeignSlots = appendUnique(uRes.PreservedForeignSlots, "hooks")
				if hasHBFile {
					uRes.RemainingBackups = appendUnique(uRes.RemainingBackups, hbPath)
				}
			}
		} else if agyHooksOwn == OwnershipOwned && agyHooksDoc != nil {
			if hasHBFile {
				var hb agyHooksBackup
				if json.Unmarshal(hbRaw, &hb) == nil && hb.HadPrevious && len(hb.Previous) > 0 {
					agyHooksDoc["agent-hud"] = hb.Previous
					restoredHooks = true
				}
			}
			if !restoredHooks {
				delete(agyHooksDoc, "agent-hud")
			}
			hooksOut, mErr := json.MarshalIndent(agyHooksDoc, "", "  ")
			if mErr != nil {
				if wroteSettings {
					rbErr := rollbackFileBytesMaybePinned(realTarget, settingsExists, rawSettings, perm, pinned)
					return port.UnwireResult{}, errors.Join(mErr, rbErr)
				}
				return port.UnwireResult{}, mErr
			}
			hooksOut = append(hooksOut, '\n')
			if wErr := writeFn(realHooks, hooksOut, hooksPerm); wErr != nil {
				// Stage-2 commit failed: roll back settings.json atomically and preserve backups & wire-state.
				if wroteSettings {
					if rbErr := rollbackFileBytesMaybePinned(realTarget, settingsExists, rawSettings, perm, pinned); rbErr != nil {
						return port.UnwireResult{}, fmt.Errorf("write %s: %w (rollback %s failed: %v)", hp, wErr, sp, rbErr)
					}
				}
				return port.UnwireResult{}, wErr
			}
			didWork = true
			if uRes != nil {
				uRes.AffectedPaths = appendUnique(uRes.AffectedPaths, hp)
				uRes.RemovedArtifacts = appendUnique(uRes.RemovedArtifacts, hp+"#agent-hud")
			}
		}
	}

	// Remove consumed backups only after both config writes succeed.
	var bkRmErr error
	if restoredBackup {
		bkRmErr = errors.Join(bkRmErr, removePathMaybePinned(bp, pinned))
	}
	if restoredHooks {
		bkRmErr = errors.Join(bkRmErr, removePathMaybePinned(hbPath, pinned))
	}
	if bkRmErr != nil {
		return port.UnwireResult{}, bkRmErr
	}

	skillRemoved, skillPath, skillForeign, skillErr := s.removeManagedSkillLocked(h)
	if skillErr != nil {
		return port.UnwireResult{}, skillErr
	}
	if skillRemoved {
		didWork = true
		if uRes != nil {
			uRes.RemovedArtifacts = appendUnique(uRes.RemovedArtifacts, skillPath)
			uRes.AffectedPaths = appendUnique(uRes.AffectedPaths, skillPath)
		}
	}
	if skillForeign && uRes != nil {
		uRes.PreservedForeignSlots = appendUnique(uRes.PreservedForeignSlots, "skill")
	}

	_, hadWS, _ := s.readWireStateReadOnly(h)
	if wsErr := s.removeWireState(h); wsErr != nil {
		return port.UnwireResult{}, wsErr
	}
	if hadWS {
		didWork = true
	}

	if uRes != nil {
		uRes.RestoredBackup = restoredBackup || restoredHooks
		switch {
		case len(uRes.PreservedForeignSlots) > 0:
			uRes.Status = "partial_foreign_preserved"
		case didWork:
			uRes.Status = "done"
		default:
			uRes.Status = "skipped"
		}
	}

	return port.UnwireResult{
		Host:            h,
		SettingsPath:    sp,
		RestoredBackup:  restoredBackup,
		RestoredCommand: restoredCmd,
	}, nil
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

func resolveCanonicalTargetAndPerm(path string) (string, os.FileMode, error) {
	perm := os.FileMode(0o600)
	resolved, err := paths.ResolveCanonicalTarget(path)
	if err != nil {
		return "", 0, err
	}
	if fi, sErr := os.Stat(resolved); sErr == nil {
		if p := fi.Mode().Perm(); p != 0 {
			perm = p
		}
	}
	return resolved, perm, nil
}

func (s *JSONSettingsStore) writeBackup(path string, b statusLineBackup) error {
	encoded, err := json.MarshalIndent(b, "", "  ")
	if err != nil {
		return err
	}
	encoded = append(encoded, '\n')
	return s.writeAtomic(path, encoded, 0o600)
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

func rollbackFileBytesMaybePinned(realTarget string, existed bool, origBytes []byte, perm os.FileMode, pinned bool) error {
	if !pinned {
		return rollbackFileBytesErr(realTarget, existed, origBytes, perm)
	}
	if existed {
		return paths.WriteFilePinned(filepath.Dir(realTarget), filepath.Base(realTarget), origBytes, perm)
	}
	return paths.RemoveRegularFilePinned(filepath.Dir(realTarget), filepath.Base(realTarget))
}
