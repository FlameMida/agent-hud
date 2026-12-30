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
	Host         string          `json:"host"`
	SettingsPath string          `json:"settingsPath,omitempty"`
	BackedUpAt   string          `json:"backedUpAt"`
	HadPrevious  bool            `json:"hadPrevious"`
	Previous     json.RawMessage `json:"previous,omitempty"`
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
		dir := paths.AgyCLIConfigDir(s.env)
		if dir == "" {
			return "", fmt.Errorf("cannot resolve Agy CLI config dir for settings.json")
		}
		return filepath.Join(dir, "settings.json"), nil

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
	switch h {
	case "claude":
		st.HooksPath = sp
	case "agy":
		if hp, hErr := s.AgyHooksPath(); hErr == nil {
			st.HooksPath = hp
			if rawH, rErr := readConfigFileBounded(hp, true); rErr == nil {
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
	if _, bErr := os.Lstat(s.backupPath(h)); bErr == nil {
		st.BackupExists = true
	}

	raw, err := readConfigFileBounded(sp, true)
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

	// Acquire hooks.json lock BEFORE wire-state leaf lock (global acyclic lock order:
	// settings.lock -> [agyHooks.lock] -> wire-state/<h>.json.lock).
	var agyHooksPath, realAgyHooks string
	var agyHooksPerm os.FileMode
	if h == "agy" {
		agyHooksPath, err = s.AgyHooksPath()
		if err != nil {
			return port.WireResult{}, err
		}
		realAgyHooks, agyHooksPerm, err = resolveCanonicalTargetAndPerm(agyHooksPath)
		if err != nil {
			return port.WireResult{}, err
		}
		unlockAgyHooks, lErr := paths.AcquireFileLock(realAgyHooks+".lock", lockStaleAge, 200*time.Millisecond)
		if lErr != nil {
			return port.WireResult{}, fmt.Errorf("lock %s: %w", realAgyHooks, lErr)
		}
		defer unlockAgyHooks()
	}

	cmdStr := formatRenderCommand(binaryPath, h)
	replaced := false
	backupPath := ""

	// Perform backup/wire-state attribution verification, pre-write cap checks, atomic commit,
	// and rollback inside wire-state/<h>.json.lock, then release BEFORE syncManagedSkillLocked.
	if err := func() error {
		unlockWS, wsLockErr := s.acquireWireStateLock(h)
		if wsLockErr != nil {
			return fmt.Errorf("lock wire-state for %s: %w", h, wsLockErr)
		}
		defer unlockWS()

		doc := make(map[string]json.RawMessage)
		var origSettingsBytes []byte
		hadOrigSettings := false
		if raw, rErr := readConfigFileBounded(realTarget, true); rErr == nil {
			origSettingsBytes = raw
			hadOrigSettings = true
			if len(strings.TrimSpace(string(raw))) > 0 {
				parsed, pErr := parseSettingsObject(raw)
				if pErr != nil {
					return fmt.Errorf("parse %s: %w", sp, pErr)
				}
				doc = parsed
			}
		} else if !errors.Is(rErr, os.ErrNotExist) {
			return rErr
		}

		existingSL, hasSL := doc["statusLine"]
		slOwn, _ := ClassifyStatusLineOwnership(h, existingSL)

		var agyHooksDoc map[string]json.RawMessage
		var agyHooksOrigBytes []byte
		var hadAgyHooksFile bool
		var agyHooksOwn OwnershipState
		var agyExistingHooksEntry json.RawMessage
		if h == "agy" {
			agyHooksDoc = make(map[string]json.RawMessage)
			if hRaw, hErr := readConfigFileBounded(realAgyHooks, true); hErr == nil {
				agyHooksOrigBytes = hRaw
				hadAgyHooksFile = true
				if len(strings.TrimSpace(string(hRaw))) > 0 {
					parsedHooks, pErr := parseSettingsObject(hRaw)
					if pErr != nil {
						return fmt.Errorf("parse %s: %w", agyHooksPath, pErr)
					}
					agyHooksDoc = parsedHooks
				}
			} else if !errors.Is(hErr, os.ErrNotExist) {
				return hErr
			}
			agyExistingHooksEntry = agyHooksDoc["agent-hud"]
			agyHooksOwn, _ = classifyAgyHooksEntry(agyExistingHooksEntry)
		}

		if opts.RequireConflictDigestMatch {
			liveDigest := claudeAgyConflictDigest(h, existingSL, agyExistingHooksEntry, nil, nil)
			if liveDigest != opts.ExpectedConflictDigest {
				return port.ErrForeignStatusLine
			}
		}
		if slOwn.IsBlockingConflict() && !replace {
			return port.ErrForeignStatusLine
		}
		if h == "agy" && agyHooksOwn.IsBlockingConflict() && !replace {
			return port.ErrForeignStatusLine
		}

		wsPrev, hasWSPrev, wsErr := s.readWireStateReadOnly(h)
		if wsErr != nil {
			return fmt.Errorf("read wire-state for %s: %w", h, wsErr)
		}
		if hasWSPrev {
			if attrErr := verifyWireStateTargetAttribution(h, wsPrev, realTarget, realAgyHooks); attrErr != nil {
				return attrErr
			}
		}

		// Verify attribution of any existing shared backup files BEFORE mutating anything.
		slBackupPath := s.backupPath(h)
		var prevSLBackupBytes []byte
		hadPrevSLBackup := false
		if oldB, bErr := readBackupFileBounded(slBackupPath); bErr == nil {
			var existingB statusLineBackup
			if uErr := json.Unmarshal(oldB, &existingB); uErr != nil {
				return fmt.Errorf("corrupt backup %s (%w); preserving untouched — resolve manually", slBackupPath, uErr)
			}
			if attrErr := verifyBackupTargetAttribution(slBackupPath, existingB.SettingsPath, realTarget); attrErr != nil {
				return attrErr
			}
			prevSLBackupBytes = oldB
			hadPrevSLBackup = true
		} else if !errors.Is(bErr, os.ErrNotExist) {
			return bErr
		}

		agyHooksBackupPath := ""
		var prevAgyHooksBackupBytes []byte
		hadPrevAgyHooksBackup := false
		if h == "agy" {
			agyHooksBackupPath = s.agyHooksBackupPath()
			if oldHB, hbErr := readBackupFileBounded(agyHooksBackupPath); hbErr == nil {
				var existingHB agyHooksBackup
				if uErr := json.Unmarshal(oldHB, &existingHB); uErr != nil {
					return fmt.Errorf("corrupt backup %s (%w); preserving untouched — resolve manually", agyHooksBackupPath, uErr)
				}
				if attrErr := verifyBackupTargetAttribution(agyHooksBackupPath, existingHB.TargetPath, realAgyHooks); attrErr != nil {
					return attrErr
				}
				prevAgyHooksBackupBytes = oldHB
				hadPrevAgyHooksBackup = true
			} else if !errors.Is(hbErr, os.ErrNotExist) {
				return hbErr
			}
		}

		// Prepare all serialized outputs and validate write caps BEFORE first disk mutation.
		var slBackupBytes []byte
		needSLBackup := slOwn.IsBlockingConflict()
		if needSLBackup {
			backupPath = slBackupPath
			var encErr error
			slBackupBytes, encErr = encodeStatusLineBackup(statusLineBackup{
				Host:         h,
				SettingsPath: realTarget,
				BackedUpAt:   currentTimeRFC3339(),
				HadPrevious:  hasSL,
				Previous:     existingSL,
			})
			if encErr != nil {
				return fmt.Errorf("backup previous statusLine: %w", encErr)
			}
			replaced = true
		}

		var agyHooksBackupBytes []byte
		needAgyHooksBackup := h == "agy" && agyHooksOwn.IsBlockingConflict()
		if needAgyHooksBackup {
			var encErr error
			agyHooksBackupBytes, encErr = encodeAgyHooksBackup(agyHooksBackup{
				Host:        "agy",
				TargetPath:  realAgyHooks,
				BackedUpAt:  currentTimeRFC3339(),
				HadPrevious: true,
				Previous:    agyExistingHooksEntry,
			})
			if encErr != nil {
				return fmt.Errorf("backup previous agy hooks: %w", encErr)
			}
			replaced = true
		}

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
		encodedSL, mErr := json.Marshal(newSL)
		if mErr != nil {
			return mErr
		}
		doc["statusLine"] = encodedSL

		if h == "claude" {
			if uErr := upsertClaudeHooks(doc, binaryPath); uErr != nil {
				return uErr
			}
		}

		outBytes, mErr := json.MarshalIndent(doc, "", "  ")
		if mErr != nil {
			return mErr
		}
		outBytes = append(outBytes, '\n')
		if szErr := checkMaxWriteBytes(sp, outBytes, paths.MaxConfigFileBytes); szErr != nil {
			return szErr
		}

		var agyHooksOut []byte
		if h == "agy" {
			entry, bErr := buildAgyHooksEntry(binaryPath)
			if bErr != nil {
				return bErr
			}
			agyHooksDoc["agent-hud"] = entry
			agyHooksOut, mErr = json.MarshalIndent(agyHooksDoc, "", "  ")
			if mErr != nil {
				return mErr
			}
			agyHooksOut = append(agyHooksOut, '\n')
			if szErr := checkMaxWriteBytes(agyHooksPath, agyHooksOut, paths.MaxConfigFileBytes); szErr != nil {
				return szErr
			}
		}

		hooksPathRec := sp
		digest := sha256HexBytes(outBytes)
		if h == "agy" {
			hooksPathRec = agyHooksPath
			digest = sha256HexBytes(outBytes, agyHooksOut)
		}
		candWS := wsPrev
		candWS.Host = h
		candWS.BinaryPath = binaryPath
		candWS.SettingsPath = sp
		candWS.StatusLineCmd = cmdStr
		candWS.HooksPath = hooksPathRec
		candWS.HooksInstalled = true
		candWS.ContentSHA256 = digest
		if _, wsEncErr := encodeWireState(candWS); wsEncErr != nil {
			return fmt.Errorf("write wire-state for %s: %w", h, wsEncErr)
		}

		rollbackBackups := func(wroteSLBk, wroteAgyHB bool) {
			if wroteSLBk {
				if hadPrevSLBackup {
					_ = writeAtomicWithPerm(slBackupPath, prevSLBackupBytes, 0o600)
				} else {
					_ = os.Remove(slBackupPath)
				}
			}
			if wroteAgyHB {
				if hadPrevAgyHooksBackup {
					_ = writeAtomicWithPerm(agyHooksBackupPath, prevAgyHooksBackupBytes, 0o600)
				} else {
					_ = os.Remove(agyHooksBackupPath)
				}
			}
		}

		wroteSLBk := false
		if needSLBackup {
			if wErr := s.writeAtomic(slBackupPath, slBackupBytes, 0o600); wErr != nil {
				return fmt.Errorf("backup previous statusLine: %w", wErr)
			}
			wroteSLBk = true
		}

		wroteAgyHB := false
		if needAgyHooksBackup {
			if wErr := s.writeAtomic(agyHooksBackupPath, agyHooksBackupBytes, 0o600); wErr != nil {
				rollbackBackups(wroteSLBk, false)
				return fmt.Errorf("backup previous agy hooks: %w", wErr)
			}
			wroteAgyHB = true
		}

		if wErr := s.writeAtomic(realTarget, outBytes, perm); wErr != nil {
			rollbackBackups(wroteSLBk, wroteAgyHB)
			return wErr
		}

		if h == "agy" {
			if wErr := s.writeAtomic(realAgyHooks, agyHooksOut, agyHooksPerm); wErr != nil {
				rollbackFileBytes(realTarget, hadOrigSettings, origSettingsBytes, perm)
				rollbackBackups(wroteSLBk, wroteAgyHB)
				return wErr
			}
		}

		if wsErr := s.mergeWireStateUnlocked(h, func(rec *WireStateRecord) {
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
			rollbackBackups(wroteSLBk, wroteAgyHB)
			return fmt.Errorf("write wire-state for %s: %w", h, wsErr)
		}
		return nil
	}(); err != nil {
		return port.WireResult{}, err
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

	// Caller holds settings.lock (and hooks.lock for agy). Check whether any shared backup
	// or wire-state exists now; if none exist, skip wire-state.lock (never create an empty
	// wire-state/ dir) and never consume later-appearing shared records while still removing
	// any owned statusLine/hooks in the host config.
	bp := s.backupPath(h)
	hasSLBkOnDisk, slStatErr := fileExistsNoFollow(bp)
	if slStatErr != nil {
		return port.UnwireResult{}, slStatErr
	}
	hbPath := ""
	hasHBBkOnDisk := false
	if h == "agy" {
		hbPath = s.agyHooksBackupPath()
		var hbStatErr error
		hasHBBkOnDisk, hbStatErr = fileExistsNoFollow(hbPath)
		if hbStatErr != nil {
			return port.UnwireResult{}, hbStatErr
		}
	}
	hasWSOnDisk, wsStatErr := fileExistsNoFollow(s.wireStatePath(h))
	if wsStatErr != nil {
		return port.UnwireResult{}, wsStatErr
	}
	consumeShared := hasSLBkOnDisk || hasHBBkOnDisk || hasWSOnDisk

	didWork := false
	restoredBackup := false
	restoredHooks := false
	restoredCmd := ""
	hadWS := false

	// Run attribution verification, bounded reads, config writes, and backup cleanup inside
	// wire-state/<h>.json.lock (when consumeShared && !pinned), then release BEFORE calling
	// removeManagedSkillLocked (skill.lock -> wire-state.lock).
	if err := func() error {
		if consumeShared && !pinned {
			unlockWS, wsLockErr := s.acquireWireStateLock(h)
			if wsLockErr != nil {
				return fmt.Errorf("lock wire-state for %s: %w", h, wsLockErr)
			}
			defer unlockWS()
		}

		var slBackup statusLineBackup
		hasSLBackupFile := false
		var hbBackup agyHooksBackup
		hasHBFile := false

		if consumeShared {
			wsRec, hasWSRec, wsErr := s.readWireStateReadOnly(h)
			if wsErr != nil {
				return wsErr
			}
			if hasWSRec {
				if attrErr := verifyWireStateTargetAttribution(h, wsRec, realTarget, realHooks); attrErr != nil {
					return attrErr
				}
				hadWS = true
			}
			if backupRaw, bErr := readBackupFileBounded(bp); bErr == nil {
				if uErr := json.Unmarshal(backupRaw, &slBackup); uErr != nil {
					return fmt.Errorf("corrupt backup %s (%w); preserving untouched — resolve manually", bp, uErr)
				}
				if attrErr := verifyBackupTargetAttribution(bp, slBackup.SettingsPath, realTarget); attrErr != nil {
					return attrErr
				}
				hasSLBackupFile = true
			} else if !errors.Is(bErr, os.ErrNotExist) {
				return bErr
			}
			if h == "agy" {
				if rawHB, hbErr := readBackupFileBounded(hbPath); hbErr == nil {
					if uErr := json.Unmarshal(rawHB, &hbBackup); uErr != nil {
						return fmt.Errorf("corrupt backup %s (%w); preserving untouched — resolve manually", hbPath, uErr)
					}
					if attrErr := verifyBackupTargetAttribution(hbPath, hbBackup.TargetPath, realHooks); attrErr != nil {
						return attrErr
					}
					hasHBFile = true
				} else if !errors.Is(hbErr, os.ErrNotExist) {
					return hbErr
				}
			}
		}

		// Read both primary settings and (for Agy) hooks.json BEFORE committing either file.
		rawSettings, rErr := readConfigFileBounded(realTarget, true)
		settingsExists := rErr == nil
		if rErr != nil && !errors.Is(rErr, os.ErrNotExist) {
			return rErr
		}
		if settingsExists && !settingsLocked {
			return fmt.Errorf("lock %s: target appeared concurrently; retry", realTarget)
		}

		var doc map[string]json.RawMessage
		slOwn := OwnershipNone
		if settingsExists && len(strings.TrimSpace(string(rawSettings))) > 0 {
			parsed, pErr := parseSettingsObject(rawSettings)
			if pErr != nil {
				return fmt.Errorf("parse %s: %w", sp, pErr)
			}
			doc = parsed
			slOwn, _ = ClassifyStatusLineOwnership(h, doc["statusLine"])
		}

		if slOwn.IsBlockingConflict() && !allowPartialForeign {
			return port.ErrForeignStatusLine
		}

		var agyHooksDoc map[string]json.RawMessage
		agyHooksOwn := OwnershipNone
		if h == "agy" {
			rawH, hrErr := readConfigFileBounded(realHooks, true)
			if hrErr != nil && !errors.Is(hrErr, os.ErrNotExist) {
				return fmt.Errorf("read %s: %w", hp, hrErr)
			}
			if hrErr == nil && !hooksLocked {
				return fmt.Errorf("lock %s: target appeared concurrently; retry", realHooks)
			}
			if hrErr == nil && len(strings.TrimSpace(string(rawH))) > 0 {
				parsedH, pErr := parseSettingsObject(rawH)
				if pErr != nil {
					return fmt.Errorf("parse %s: %w", hp, pErr)
				}
				agyHooksDoc = parsedH
				agyHooksOwn, _ = classifyAgyHooksEntry(agyHooksDoc["agent-hud"])
			}
		}

		// Prepare settings.json and (for Agy) hooks.json outputs and check write caps BEFORE writing either.
		settingsChanged := false
		var settingsOut []byte
		if settingsExists && doc != nil {
			if slOwn.IsBlockingConflict() {
				if uRes != nil {
					uRes.PreservedForeignSlots = appendUnique(uRes.PreservedForeignSlots, "statusLine")
					if hasSLBackupFile {
						uRes.RemainingBackups = appendUnique(uRes.RemainingBackups, bp)
					}
				}
			} else if slOwn == OwnershipOwned || hasSLBackupFile {
				if hasSLBackupFile && slBackup.HadPrevious && len(slBackup.Previous) > 0 {
					doc["statusLine"] = slBackup.Previous
					restoredBackup = true
					restoredCmd = extractStatusLineCommand(slBackup.Previous)
					settingsChanged = true
				}
				if !restoredBackup && slOwn == OwnershipOwned {
					delete(doc, "statusLine")
					settingsChanged = true
				}
			}

			if h == "claude" && len(collectOwnedClaudeHookBinaries(doc)) > 0 {
				if rmErr := removeClaudeHooks(doc); rmErr != nil {
					return rmErr
				}
				settingsChanged = true
			}

			if settingsChanged {
				var mErr error
				settingsOut, mErr = json.MarshalIndent(doc, "", "  ")
				if mErr != nil {
					return mErr
				}
				settingsOut = append(settingsOut, '\n')
				if szErr := checkMaxWriteBytes(sp, settingsOut, paths.MaxConfigFileBytes); szErr != nil {
					return szErr
				}
			}
		}

		hooksChanged := false
		var hooksOut []byte
		if h == "agy" {
			if agyHooksOwn.IsBlockingConflict() {
				if uRes != nil {
					uRes.PreservedForeignSlots = appendUnique(uRes.PreservedForeignSlots, "hooks")
					if hasHBFile {
						uRes.RemainingBackups = appendUnique(uRes.RemainingBackups, hbPath)
					}
				}
			} else if agyHooksOwn == OwnershipOwned && agyHooksDoc != nil {
				if hasHBFile && hbBackup.HadPrevious && len(hbBackup.Previous) > 0 {
					agyHooksDoc["agent-hud"] = hbBackup.Previous
					restoredHooks = true
				}
				if !restoredHooks {
					delete(agyHooksDoc, "agent-hud")
				}
				var mErr error
				hooksOut, mErr = json.MarshalIndent(agyHooksDoc, "", "  ")
				if mErr != nil {
					return mErr
				}
				hooksOut = append(hooksOut, '\n')
				if szErr := checkMaxWriteBytes(hp, hooksOut, paths.MaxConfigFileBytes); szErr != nil {
					return szErr
				}
				hooksChanged = true
			}
		}

		wroteSettings := false
		if settingsChanged {
			if wErr := writeFn(realTarget, settingsOut, perm); wErr != nil {
				return wErr
			}
			wroteSettings = true
			didWork = true
			if uRes != nil {
				uRes.AffectedPaths = appendUnique(uRes.AffectedPaths, sp)
			}
		}

		if hooksChanged {
			if wErr := writeFn(realHooks, hooksOut, hooksPerm); wErr != nil {
				// Stage-2 commit failed: roll back settings.json atomically and preserve backups & wire-state.
				if wroteSettings {
					if rbErr := rollbackFileBytesMaybePinned(realTarget, settingsExists, rawSettings, perm, pinned); rbErr != nil {
						return fmt.Errorf("write %s: %w (rollback %s failed: %v)", hp, wErr, sp, rbErr)
					}
				}
				return wErr
			}
			didWork = true
			if uRes != nil {
				uRes.AffectedPaths = appendUnique(uRes.AffectedPaths, hp)
				uRes.RemovedArtifacts = appendUnique(uRes.RemovedArtifacts, hp+"#agent-hud")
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
			return bkRmErr
		}
		return nil
	}(); err != nil {
		return port.UnwireResult{}, err
	}

	if consumeShared {
		skillRemoved, skillPath, skillForeign, skillErr := s.removeManagedSkillLocked(h, pinned)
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

		if hadWS {
			if err := func() error {
				if !pinned {
					unlockWS, wsLockErr := s.acquireWireStateLock(h)
					if wsLockErr != nil {
						return wsLockErr
					}
					defer unlockWS()
				}
				wsRec, hasWSRec, wsErr := s.readWireStateReadOnly(h)
				if wsErr != nil {
					return wsErr
				}
				if hasWSRec {
					if attrErr := verifyWireStateTargetAttribution(h, wsRec, realTarget, realHooks); attrErr != nil {
						return attrErr
					}
					if rmErr := s.removeWireStateUnlocked(h); rmErr != nil {
						return rmErr
					}
					didWork = true
				}
				return nil
			}(); err != nil {
				return port.UnwireResult{}, err
			}
		}
	} else if uRes != nil && s.hasForeignSkillPresentReadOnly(h) {
		uRes.PreservedForeignSlots = appendUnique(uRes.PreservedForeignSlots, "skill")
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

func encodeStatusLineBackup(b statusLineBackup) ([]byte, error) {
	encoded, err := json.MarshalIndent(b, "", "  ")
	if err != nil {
		return nil, err
	}
	encoded = append(encoded, '\n')
	if err := checkMaxWriteBytes(b.Host+"-statusline.json", encoded, paths.MaxConfigFileBytes); err != nil {
		return nil, err
	}
	return encoded, nil
}

func (s *JSONSettingsStore) writeBackup(path string, b statusLineBackup) error {
	encoded, err := encodeStatusLineBackup(b)
	if err != nil {
		return err
	}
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
