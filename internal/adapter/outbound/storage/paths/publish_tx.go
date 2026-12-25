package paths

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

var (
	// ErrUnrecoverablePublishTx indicates a corrupt, inconsistent, or generation-invalidated publish transaction or invalidated-gen record.
	ErrUnrecoverablePublishTx = errors.New("unrecoverable publish transaction")
	// ErrPublishLockBusy indicates an active live publisher holds the publish lock.
	ErrPublishLockBusy = errors.New("publish lock held by another active process")
	// ErrPublishLockUnverifiable indicates bin/agent-hud.lock is empty, truncated, symlinked, a directory, or has unverifiable PID liveness.
	ErrPublishLockUnverifiable = errors.New("publish lock is unverifiable")

	// OldBinaryNameRegex matches Windows rename-aside backup binaries (.agent-hud.old.<ts>.<pid>.<4hex>.exe).
	OldBinaryNameRegex = regexp.MustCompile(`^\.agent-hud\.old\.([0-9]+)\.([0-9]+)\.[0-9a-f]{4}\.exe$`)
	// UpdateTempNameRegex matches staged sibling update binaries (.agent-hud.upd.<ts>.<pid>.<4hex>[.exe]).
	UpdateTempNameRegex = regexp.MustCompile(`^\.agent-hud\.upd\.([0-9]+)\.([0-9]+)\.[0-9a-f]{4}(\.exe)?$`)
	// LockTempNameRegex matches private temporary hardlink lock files (.agent-hud.lock.tmp.<pid>.<8hex>).
	LockTempNameRegex = regexp.MustCompile(`^\.agent-hud\.lock\.tmp\.([0-9]+)\.[0-9a-f]{8}$`)
)

// PublishLockHooks allows deterministic concurrency interleaving tests inside AcquirePublishLockWithHooks.
type PublishLockHooks struct {
	BeforeInvalidateWrite func()
	BeforeRemoveDeadLock  func()
}

// PublishTx represents the persisted 5-state publish transaction journal (<DataDir>/bin/.agent-hud-publish-tx.json).
type PublishTx struct {
	SchemaVersion   int    `json:"schemaVersion"`
	TxID            string `json:"txId"`
	PID             int    `json:"pid"`
	State           string `json:"state"` // "prepared"|"old_moved"|"new_activated"|"provenance_committed"|"rollback_pending"
	TargetName      string `json:"targetName"`
	OldName         string `json:"oldName"`
	TmpName         string `json:"tmpName"`
	OldSHA256       string `json:"oldSha256"`
	NewSHA256       string `json:"newSha256"`
	OldPublishGenID string `json:"oldPublishGenId,omitempty"`
	NewPublishGenID string `json:"newPublishGenId"`
	NewVersion      string `json:"newVersion"`
	CreatedAtUnix   int64  `json:"createdAtUnix"`
}

// GenInvalidatedRecord is the modern-only record of publishGenIds invalidated after legacy publisher crashes.
type GenInvalidatedRecord struct {
	SchemaVersion            int      `json:"schemaVersion"`
	InvalidatedPublishGenIDs []string `json:"invalidatedPublishGenIds"`
}

// ReplaceBinaryTxParams configures ReplaceBinaryWithTx.
type ReplaceBinaryTxParams struct {
	BinDir              string
	GOOS                string
	NewBytes            []byte
	NewSHA256           string
	NewVersion          string
	OldSHA256           string
	OldPublishGenID     string
	RenameFn            func(oldpath, newpath string) error
	ProvenanceWriteHook func() error
	CrashPoint          string // test-only: "after_normalize"|"after_prepared"|"after_old_moved"|"after_rename"|"after_provenance"
}

// ReplaceBinaryTxResult reports the committed publish generation and optional old backup name.
type ReplaceBinaryTxResult struct {
	NewPublishGenID string
	OldName         string
}

func randomHexBytes(n int) (string, error) {
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

// LoadInvalidatedPublishGenIDs strictly validates and loads <binDir>/.agent-hud-gen-invalidated.json via OpenPinnedRoot.
// Missing file returns empty map and nil error; corrupt/symlink/oversized/invalid entries return ErrUnrecoverablePublishTx.
func LoadInvalidatedPublishGenIDs(binDir string) (map[string]bool, error) {
	root, err := OpenPinnedRoot(binDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return map[string]bool{}, nil
		}
		return nil, fmt.Errorf("%w: open binDir: %v", ErrUnrecoverablePublishTx, err)
	}
	defer func() { _ = root.Close() }()
	return loadInvalidatedGenIDsPinned(root)
}

func loadInvalidatedGenIDsPinned(root *os.Root) (map[string]bool, error) {
	fi, lErr := root.Lstat(genInvalidatedFile)
	if lErr != nil {
		if errors.Is(lErr, os.ErrNotExist) {
			return map[string]bool{}, nil
		}
		return nil, fmt.Errorf("%w: lstat %s: %v", ErrUnrecoverablePublishTx, genInvalidatedFile, lErr)
	}
	if fi.Mode()&os.ModeSymlink != 0 || !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("%w: %s is symlink or non-regular file", ErrUnrecoverablePublishTx, genInvalidatedFile)
	}
	if fi.Size() > maxGenInvalidatedBytes {
		return nil, fmt.Errorf("%w: %s exceeds %d bytes", ErrUnrecoverablePublishTx, genInvalidatedFile, maxGenInvalidatedBytes)
	}
	raw, rErr := root.ReadFile(genInvalidatedFile)
	if rErr != nil {
		return nil, fmt.Errorf("%w: read %s: %v", ErrUnrecoverablePublishTx, genInvalidatedFile, rErr)
	}
	if len(raw) > maxGenInvalidatedBytes {
		return nil, fmt.Errorf("%w: %s exceeds %d bytes", ErrUnrecoverablePublishTx, genInvalidatedFile, maxGenInvalidatedBytes)
	}
	var doc GenInvalidatedRecord
	if uErr := json.Unmarshal(raw, &doc); uErr != nil {
		return nil, fmt.Errorf("%w: parse %s: %v", ErrUnrecoverablePublishTx, genInvalidatedFile, uErr)
	}
	if doc.SchemaVersion != 1 {
		return nil, fmt.Errorf("%w: invalid schemaVersion %d in %s", ErrUnrecoverablePublishTx, doc.SchemaVersion, genInvalidatedFile)
	}
	out := make(map[string]bool, len(doc.InvalidatedPublishGenIDs))
	for _, id := range doc.InvalidatedPublishGenIDs {
		if !isHex16(id) {
			return nil, fmt.Errorf("%w: invalid publishGenId %q in %s", ErrUnrecoverablePublishTx, id, genInvalidatedFile)
		}
		out[id] = true
	}
	return out, nil
}

// recordInvalidatedPublishGenIDsLocked merges, deduplicates, checks compact JSON size <= 65536 bytes
// (NEVER truncating or evicting), and atomically writes .agent-hud-gen-invalidated.json under publish.flock EX.
func recordInvalidatedPublishGenIDsLocked(binDir string, addIDs []string) error {
	existing, err := LoadInvalidatedPublishGenIDs(binDir)
	if err != nil {
		return err
	}
	changed := false
	for _, id := range addIDs {
		if isHex16(id) && !existing[id] {
			existing[id] = true
			changed = true
		}
	}
	if !changed && len(addIDs) == 0 {
		return nil
	}
	sorted := make([]string, 0, len(existing))
	for id := range existing {
		sorted = append(sorted, id)
	}
	sort.Strings(sorted)
	raw, err := json.Marshal(GenInvalidatedRecord{
		SchemaVersion:            1,
		InvalidatedPublishGenIDs: sorted,
	})
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	if len(raw) > maxGenInvalidatedBytes {
		return fmt.Errorf("%w: %s would exceed %d bytes (%d bytes); refusing silent truncation", ErrUnrecoverablePublishTx, genInvalidatedFile, maxGenInvalidatedBytes, len(raw))
	}
	return WriteFilePinned(binDir, genInvalidatedFile, raw, 0o600)
}

func collectPublishGenIDsReadOnly(binDir string) ([]string, error) {
	var collected []string
	seen := make(map[string]bool)
	add := func(id string) {
		if isHex16(id) && !seen[id] {
			seen[id] = true
			collected = append(collected, id)
		}
	}

	readIfRegular := func(path string) ([]byte, bool, error) {
		fi, err := os.Lstat(path)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return nil, false, nil
			}
			return nil, false, err
		}
		if fi.Mode()&os.ModeSymlink != 0 || !fi.Mode().IsRegular() {
			return nil, false, nil
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return nil, false, err
		}
		return raw, true, nil
	}

	if raw, ok, err := readIfRegular(filepath.Join(binDir, managedBinaryMetadataFile)); err != nil {
		return nil, err
	} else if ok {
		var meta ManagedBinaryMetadata
		if json.Unmarshal(raw, &meta) == nil {
			add(meta.PublishGenID)
		}
	}

	if raw, ok, err := readIfRegular(filepath.Join(binDir, publishTxFile)); err != nil {
		return nil, err
	} else if ok {
		var tx PublishTx
		if json.Unmarshal(raw, &tx) == nil {
			add(tx.OldPublishGenID)
			add(tx.NewPublishGenID)
		}
	}
	return collected, nil
}

func verifyLockUnchanged(lockPath, expectedToken string, expectedInfo os.FileInfo) bool {
	curInfo, err := os.Lstat(lockPath)
	if err != nil || curInfo.Mode()&os.ModeSymlink != 0 || !curInfo.Mode().IsRegular() {
		return false
	}
	if expectedInfo != nil && !os.SameFile(expectedInfo, curInfo) {
		return false
	}
	curRaw, err := os.ReadFile(lockPath)
	if err != nil {
		return false
	}
	return string(curRaw) == expectedToken
}

// AcquirePublishLock acquires the permanent OS-kernel bin/agent-hud-publish.flock EX lock
// and publishes a verified full-token compatibility lock at bin/agent-hud.lock via exact-target hardlink.
func AcquirePublishLock(binDir string, waitBudget time.Duration) (func(), error) {
	return AcquirePublishLockWithHooks(binDir, waitBudget, PublishLockHooks{})
}

// AcquirePublishLockWithHooks is identical to AcquirePublishLock with optional test hooks for interleaving barriers.
func AcquirePublishLockWithHooks(binDir string, waitBudget time.Duration, hooks PublishLockHooks) (func(), error) {
	if strings.TrimSpace(binDir) == "" {
		return nil, errors.New("bin directory is empty")
	}
	if err := os.MkdirAll(binDir, 0o700); err != nil {
		return nil, err
	}
	if waitBudget < 0 {
		waitBudget = 0
	}

	flockPath := filepath.Join(binDir, publishFlockFile)
	lockPath := filepath.Join(binDir, "agent-hud.lock")
	deadline := time.Now().Add(waitBudget)

	sleepRetry := func() bool {
		if !time.Now().Before(deadline) {
			return false
		}
		rem := time.Until(deadline)
		d := 5 * time.Millisecond
		if rem < d {
			d = rem
		}
		time.Sleep(d)
		return true
	}

	for {
		unlockFlock, acq, err := TryAcquireFileLock(flockPath)
		if err != nil {
			return nil, err
		}
		if !acq {
			if !sleepRetry() {
				return nil, ErrPublishLockBusy
			}
			continue
		}

		// Inside permanent publish.flock EX: publish full-token bin/agent-hud.lock via exact-target os.Link.
		token := fmt.Sprintf("pid=%d-modern-%d-%d\n", os.Getpid(), time.Now().UnixNano(), lockTokenSeq.Add(1))
		lockInfo, published, pubErr := publishModernCompatLock(binDir, lockPath, token)
		if pubErr != nil {
			unlockFlock()
			return nil, pubErr
		}
		if published {
			var once sync.Once
			return func() {
				once.Do(func() {
					_, _ = removeLockIfUnchanged(lockPath, token, lockInfo)
					unlockFlock()
				})
			}, nil
		}

		// bin/agent-hud.lock already exists: inspect strictly without following symlinks.
		existingInfo, lErr := os.Lstat(lockPath)
		if lErr != nil {
			if errors.Is(lErr, os.ErrNotExist) {
				unlockFlock()
				continue
			}
			unlockFlock()
			if !sleepRetry() {
				return nil, ErrPublishLockUnverifiable
			}
			continue
		}
		if existingInfo.Mode()&os.ModeSymlink != 0 || !existingInfo.Mode().IsRegular() {
			unlockFlock()
			if !sleepRetry() {
				return nil, ErrPublishLockUnverifiable
			}
			continue
		}
		rawBytes, rErr := os.ReadFile(lockPath)
		if rErr != nil {
			unlockFlock()
			if !sleepRetry() {
				return nil, ErrPublishLockUnverifiable
			}
			continue
		}
		existingToken := string(rawBytes)
		pid, isModern, ok := parseStrictPublishLockToken(existingToken)
		if !ok {
			// Empty, truncated, missing newline, or invalid token -> LockUnknown (NEVER forcibly broken!).
			unlockFlock()
			if !sleepRetry() {
				return nil, ErrPublishLockUnverifiable
			}
			continue
		}

		liveness := pidProbeFn(pid)
		switch liveness {
		case LockAlive:
			unlockFlock()
			if !sleepRetry() {
				return nil, ErrPublishLockBusy
			}
			continue

		case LockUnknown:
			unlockFlock()
			if !sleepRetry() {
				return nil, ErrPublishLockUnverifiable
			}
			continue

		case LockDead:
			if isModern {
				if hooks.BeforeRemoveDeadLock != nil {
					hooks.BeforeRemoveDeadLock()
				}
				removed, rmErr := removeLockIfUnchanged(lockPath, existingToken, existingInfo)
				unlockFlock()
				if rmErr != nil {
					return nil, rmErr
				}
				if !removed {
					if !sleepRetry() {
						return nil, ErrPublishLockBusy
					}
					continue
				}
				continue
			}

			// Legacy dead lock (isModern == false):
			// Step (a): Read-only collect publishGenIds (NEVER overwrite .agent-hud-managed.json!).
			collected, cErr := collectPublishGenIDsReadOnly(binDir)
			if cErr != nil {
				unlockFlock()
				return nil, cErr
			}

			if hooks.BeforeInvalidateWrite != nil {
				hooks.BeforeInvalidateWrite()
			}

			// Re-verify legacy dead lock is unchanged BEFORE writing .agent-hud-gen-invalidated.json!
			if !verifyLockUnchanged(lockPath, existingToken, existingInfo) {
				unlockFlock()
				if !sleepRetry() {
					return nil, ErrPublishLockBusy
				}
				continue
			}

			if len(collected) > 0 {
				if invErr := recordInvalidatedPublishGenIDsLocked(binDir, collected); invErr != nil {
					unlockFlock()
					return nil, invErr
				}
			} else {
				// Still validate existing .agent-hud-gen-invalidated.json integrity before reclaiming.
				if _, invErr := LoadInvalidatedPublishGenIDs(binDir); invErr != nil {
					unlockFlock()
					return nil, invErr
				}
			}

			// Step (b): Legacy uncertainty takes precedence over open modern tx -> fail closed without removing lock!
			if _, txErr := os.Lstat(filepath.Join(binDir, publishTxFile)); txErr == nil || !errors.Is(txErr, os.ErrNotExist) {
				unlockFlock()
				return nil, fmt.Errorf("%w: legacy dead lock coexists with %s", ErrUnrecoverablePublishTx, publishTxFile)
			}

			// Step (c): Tight-to-delete ownership verification before removing legacy dead lock.
			if hooks.BeforeRemoveDeadLock != nil {
				hooks.BeforeRemoveDeadLock()
			}
			removed, rmErr := removeLockIfUnchanged(lockPath, existingToken, existingInfo)
			unlockFlock()
			if rmErr != nil {
				return nil, rmErr
			}
			if !removed {
				if !sleepRetry() {
					return nil, ErrPublishLockBusy
				}
				continue
			}
			continue
		}
	}
}

func publishModernCompatLock(binDir, lockPath, token string) (os.FileInfo, bool, error) {
	rand8, err := randomHexBytes(4)
	if err != nil {
		return nil, false, err
	}
	tmpPath := filepath.Join(binDir, fmt.Sprintf(".agent-hud.lock.tmp.%d.%s", os.Getpid(), rand8))
	f, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, false, err
	}
	if _, wErr := f.WriteString(token); wErr != nil {
		_ = f.Close()
		_ = os.Remove(tmpPath)
		return nil, false, wErr
	}
	if sErr := f.Sync(); sErr != nil {
		_ = f.Close()
		_ = os.Remove(tmpPath)
		return nil, false, sErr
	}
	tmpInfo, statErr := f.Stat()
	if cErr := f.Close(); cErr != nil {
		_ = os.Remove(tmpPath)
		return nil, false, cErr
	}
	if statErr != nil {
		_ = os.Remove(tmpPath)
		return nil, false, statErr
	}

	linkErr := os.Link(tmpPath, lockPath)
	if linkErr == nil {
		// Mandatory post-publish strong verification BEFORE removing temp file!
		linkInfo, lErr := os.Lstat(lockPath)
		_ = os.Remove(tmpPath)
		if lErr != nil || linkInfo.Mode()&os.ModeSymlink != 0 || !linkInfo.Mode().IsRegular() || !os.SameFile(tmpInfo, linkInfo) {
			return nil, false, ErrPublishLockUnverifiable
		}
		return linkInfo, true, nil
	}
	_ = os.Remove(tmpPath)

	if errors.Is(linkErr, os.ErrExist) {
		return nil, false, nil
	}

	if isHardlinkUnsupportedErr(linkErr) {
		// Fallback to O_CREATE|O_EXCL only when filesystem does not support hardlinks (NEVER on EEXIST!).
		if _, lErr := os.Lstat(lockPath); lErr == nil {
			return nil, false, nil
		} else if !errors.Is(lErr, os.ErrNotExist) {
			return nil, false, lErr
		}
		ef, eErr := os.OpenFile(lockPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if eErr != nil {
			if errors.Is(eErr, os.ErrExist) {
				return nil, false, nil
			}
			return nil, false, eErr
		}
		if _, wErr := ef.WriteString(token); wErr != nil {
			_ = ef.Close()
			_ = os.Remove(lockPath)
			return nil, false, wErr
		}
		_ = ef.Sync()
		fi, _ := ef.Stat()
		if cErr := ef.Close(); cErr != nil {
			_ = os.Remove(lockPath)
			return nil, false, cErr
		}
		return fi, true, nil
	}

	// On some OSes linking over a directory returns EEXIST/EISDIR/EPERM. Check if lockPath already exists!
	if _, lErr := os.Lstat(lockPath); lErr == nil {
		return nil, false, nil
	}
	return nil, false, linkErr
}

func validatePublishTxFields(tx PublishTx, goos string) error {
	if tx.SchemaVersion != 1 {
		return fmt.Errorf("%w: invalid schemaVersion %d", ErrUnrecoverablePublishTx, tx.SchemaVersion)
	}
	if !isHex16(tx.TxID) || !isHex16(tx.NewPublishGenID) {
		return fmt.Errorf("%w: txId and newPublishGenId must be 16-hex", ErrUnrecoverablePublishTx)
	}
	if tx.OldPublishGenID != "" && !isHex16(tx.OldPublishGenID) {
		return fmt.Errorf("%w: oldPublishGenId must be empty or 16-hex", ErrUnrecoverablePublishTx)
	}
	switch tx.State {
	case "prepared", "old_moved", "new_activated", "provenance_committed", "rollback_pending":
	default:
		return fmt.Errorf("%w: unknown tx state %q", ErrUnrecoverablePublishTx, tx.State)
	}
	if tx.TargetName != binaryNameForOS(goos) {
		return fmt.Errorf("%w: invalid targetName %q", ErrUnrecoverablePublishTx, tx.TargetName)
	}
	if goos == "windows" {
		if !reUpdateTempNameWin.MatchString(tx.TmpName) {
			return fmt.Errorf("%w: invalid windows tmpName %q", ErrUnrecoverablePublishTx, tx.TmpName)
		}
		if tx.OldSHA256 != "" {
			if !OldBinaryNameRegex.MatchString(tx.OldName) {
				return fmt.Errorf("%w: invalid windows oldName %q", ErrUnrecoverablePublishTx, tx.OldName)
			}
		} else if tx.OldName != "" {
			return fmt.Errorf("%w: oldName must be empty on fresh install", ErrUnrecoverablePublishTx)
		}
	} else {
		if !reUpdateTempNameUnix.MatchString(tx.TmpName) {
			return fmt.Errorf("%w: invalid posix tmpName %q", ErrUnrecoverablePublishTx, tx.TmpName)
		}
		if tx.OldName != "" {
			return fmt.Errorf("%w: oldName must be empty on POSIX", ErrUnrecoverablePublishTx)
		}
	}
	if !isHex64(tx.NewSHA256) || (tx.OldSHA256 != "" && !isHex64(tx.OldSHA256)) {
		return fmt.Errorf("%w: invalid tx sha256", ErrUnrecoverablePublishTx)
	}
	if tx.TargetName == tx.TmpName || (tx.OldName != "" && (tx.OldName == tx.TargetName || tx.OldName == tx.TmpName)) {
		return fmt.Errorf("%w: tx filenames must be distinct", ErrUnrecoverablePublishTx)
	}
	if tx.State == "old_moved" && (tx.OldName == "" || tx.OldSHA256 == "") {
		return fmt.Errorf("%w: old_moved requires non-empty oldName and oldSha256", ErrUnrecoverablePublishTx)
	}
	return nil
}

func inspectPinnedTxRegularFile(root *os.Root, name string) (exists bool, sha string, err error) {
	if name == "" {
		return false, "", nil
	}
	fi, lErr := root.Lstat(name)
	if lErr != nil {
		if errors.Is(lErr, os.ErrNotExist) {
			return false, "", nil
		}
		return false, "", lErr
	}
	if fi.Mode()&os.ModeSymlink != 0 || !fi.Mode().IsRegular() {
		return true, "", fmt.Errorf("%w: %s is symlink or non-regular file", ErrUnrecoverablePublishTx, name)
	}
	raw, rErr := root.ReadFile(name)
	if rErr != nil {
		return true, "", rErr
	}
	return true, sha256HexBytes(raw), nil
}

func inspectPinnedManagedMeta(root *os.Root) (meta ManagedBinaryMetadata, exists bool, err error) {
	fi, lErr := root.Lstat(managedBinaryMetadataFile)
	if lErr != nil {
		if errors.Is(lErr, os.ErrNotExist) {
			return ManagedBinaryMetadata{}, false, nil
		}
		return ManagedBinaryMetadata{}, false, lErr
	}
	if fi.Mode()&os.ModeSymlink != 0 || !fi.Mode().IsRegular() {
		return ManagedBinaryMetadata{}, true, fmt.Errorf("%w: %s is symlink or non-regular file", ErrUnrecoverablePublishTx, managedBinaryMetadataFile)
	}
	raw, rErr := root.ReadFile(managedBinaryMetadataFile)
	if rErr != nil {
		return ManagedBinaryMetadata{}, true, rErr
	}
	if uErr := json.Unmarshal(raw, &meta); uErr != nil {
		return ManagedBinaryMetadata{}, true, fmt.Errorf("%w: corrupt %s: %v", ErrUnrecoverablePublishTx, managedBinaryMetadataFile, uErr)
	}
	if meta.SchemaVersion != 1 || meta.BinaryName == "" || !isHex64(meta.SHA256) || (meta.PublishGenID != "" && !isHex16(meta.PublishGenID)) {
		return ManagedBinaryMetadata{}, true, fmt.Errorf("%w: invalid %s schema", ErrUnrecoverablePublishTx, managedBinaryMetadataFile)
	}
	return meta, true, nil
}

func writePublishTxAtomic(binDir string, tx PublishTx) error {
	raw, err := json.Marshal(tx)
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	return WriteFilePinned(binDir, publishTxFile, raw, 0o600)
}

func removeVerifiedTmpPinned(root *os.Root, tmpName, expectedNewSHA string) error {
	exists, sha, err := inspectPinnedTxRegularFile(root, tmpName)
	if err != nil {
		return fmt.Errorf("%w: verify tmp before delete: %v", ErrUnrecoverablePublishTx, err)
	}
	if !exists {
		return nil
	}
	if sha != expectedNewSHA {
		return fmt.Errorf("%w: tmp %s SHA mismatch before delete", ErrUnrecoverablePublishTx, tmpName)
	}
	return root.Remove(tmpName)
}

// RecoverInterruptedPublishTx validates .agent-hud-gen-invalidated.json unconditionally (even when no tx exists),
// then executes the closed, re-entrant 5-state 14-row publish transaction recovery truth table under publish.flock.
func RecoverInterruptedPublishTx(binDir, goos string) error {
	if strings.TrimSpace(binDir) == "" {
		return nil
	}
	if goos == "" {
		goos = runtime.GOOS
	}
	root, err := OpenPinnedRoot(binDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("%w: open binDir: %v", ErrUnrecoverablePublishTx, err)
	}
	defer func() { _ = root.Close() }()

	// Step 1: Unconditionally validate .agent-hud-gen-invalidated.json BEFORE checking tx presence!
	invalidatedSet, invErr := loadInvalidatedGenIDsPinned(root)
	if invErr != nil {
		return invErr
	}

	// Step 2: Check .agent-hud-publish-tx.json.
	txInfo, txStatErr := root.Lstat(publishTxFile)
	if txStatErr != nil {
		if errors.Is(txStatErr, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("%w: lstat %s: %v", ErrUnrecoverablePublishTx, publishTxFile, txStatErr)
	}
	if txInfo.Mode()&os.ModeSymlink != 0 || !txInfo.Mode().IsRegular() {
		return fmt.Errorf("%w: %s is symlink or non-regular file", ErrUnrecoverablePublishTx, publishTxFile)
	}
	txRaw, rErr := root.ReadFile(publishTxFile)
	if rErr != nil {
		return fmt.Errorf("%w: read %s: %v", ErrUnrecoverablePublishTx, publishTxFile, rErr)
	}
	var tx PublishTx
	if uErr := json.Unmarshal(txRaw, &tx); uErr != nil {
		return fmt.Errorf("%w: corrupt %s: %v", ErrUnrecoverablePublishTx, publishTxFile, uErr)
	}
	if vErr := validatePublishTxFields(tx, goos); vErr != nil {
		return vErr
	}

	// Never trust or re-grant any invalidated publishGenId!
	if (tx.OldPublishGenID != "" && invalidatedSet[tx.OldPublishGenID]) || invalidatedSet[tx.NewPublishGenID] {
		return fmt.Errorf("%w: tx references invalidated publishGenId", ErrUnrecoverablePublishTx)
	}

	targetExists, targetSHA, err := inspectPinnedTxRegularFile(root, tx.TargetName)
	if err != nil {
		return fmt.Errorf("%w: inspect target: %v", ErrUnrecoverablePublishTx, err)
	}
	oldExists, oldSHA, err := inspectPinnedTxRegularFile(root, tx.OldName)
	if err != nil {
		return fmt.Errorf("%w: inspect old: %v", ErrUnrecoverablePublishTx, err)
	}
	tmpExists, tmpSHA, err := inspectPinnedTxRegularFile(root, tx.TmpName)
	if err != nil {
		return fmt.Errorf("%w: inspect tmp: %v", ErrUnrecoverablePublishTx, err)
	}
	liveMeta, metaExists, err := inspectPinnedManagedMeta(root)
	if err != nil {
		return err
	}

	metaMatches := func(wantSHA, wantGen string) bool {
		return metaExists && liveMeta.BinaryName == tx.TargetName && liveMeta.SHA256 == wantSHA && liveMeta.PublishGenID == wantGen
	}
	tmpMatchesOrAbsent := !tmpExists || tmpSHA == tx.NewSHA256
	oldAbsentOrEmpty := tx.OldName == "" || !oldExists
	oldValidOrAbsent := tx.OldName == "" || !oldExists || oldSHA == tx.OldSHA256

	persistRollback := func() error {
		if tx.State == "rollback_pending" {
			return nil
		}
		tx.State = "rollback_pending"
		return writePublishTxAtomic(binDir, tx)
	}
	rollForwardCommit := func() error {
		if tx.OldSHA256 == "" {
			if metaExists && !metaMatches(tx.NewSHA256, tx.NewPublishGenID) {
				return fmt.Errorf("%w: roll-forward fresh install metadata mismatch", ErrUnrecoverablePublishTx)
			}
		} else {
			if !metaMatches(tx.OldSHA256, tx.OldPublishGenID) && !metaMatches(tx.NewSHA256, tx.NewPublishGenID) {
				return fmt.Errorf("%w: roll-forward upgrade metadata generation mismatch", ErrUnrecoverablePublishTx)
			}
		}
		if err := writeManagedMetadataAtomic(binDir, ManagedBinaryMetadata{
			SchemaVersion:   1,
			BinaryName:      tx.TargetName,
			SHA256:          tx.NewSHA256,
			InstalledAtUnix: time.Now().Unix(),
			PublishGenID:    tx.NewPublishGenID,
		}); err != nil {
			return err
		}
		tx.State = "provenance_committed"
		if err := writePublishTxAtomic(binDir, tx); err != nil {
			return err
		}
		return root.Remove(publishTxFile)
	}
	checkFreshRollbackMeta := func() error {
		if metaExists {
			return fmt.Errorf("%w: unexpected existing metadata on fresh-install rollback", ErrUnrecoverablePublishTx)
		}
		return nil
	}
	checkUpgradeRollbackMeta := func() error {
		if !metaMatches(tx.OldSHA256, tx.OldPublishGenID) {
			return fmt.Errorf("%w: upgrade rollback metadata generation mismatch (refusing to re-grant publishGenId)", ErrUnrecoverablePublishTx)
		}
		return nil
	}

	switch tx.State {
	case "rollback_pending":
		// Row R0a: fresh install rollback
		if tx.OldSHA256 == "" && !targetExists && tmpMatchesOrAbsent {
			if err := checkFreshRollbackMeta(); err != nil {
				return err
			}
			if tmpExists {
				if err := removeVerifiedTmpPinned(root, tx.TmpName, tx.NewSHA256); err != nil {
					return err
				}
			}
			return root.Remove(publishTxFile)
		}
		// Row R0b: Windows upgrade restore old
		if tx.OldName != "" && tx.OldSHA256 != "" && !targetExists && oldExists && oldSHA == tx.OldSHA256 && tmpMatchesOrAbsent {
			if err := checkUpgradeRollbackMeta(); err != nil {
				return err
			}
			if err := root.Rename(tx.OldName, tx.TargetName); err != nil {
				return err
			}
			if tmpExists {
				if err := removeVerifiedTmpPinned(root, tx.TmpName, tx.NewSHA256); err != nil {
					return err
				}
			}
			return root.Remove(publishTxFile)
		}
		// Row R0c: target already holds oldSha256 (POSIX or Windows post-restore, including same-SHA)
		if tx.OldSHA256 != "" && targetExists && targetSHA == tx.OldSHA256 && oldAbsentOrEmpty && tmpMatchesOrAbsent {
			if err := checkUpgradeRollbackMeta(); err != nil {
				return err
			}
			if tmpExists {
				if err := removeVerifiedTmpPinned(root, tx.TmpName, tx.NewSHA256); err != nil {
					return err
				}
			}
			return root.Remove(publishTxFile)
		}

	case "prepared":
		// Row 1a: upgrade before move, tmp present with newSha256
		if tx.OldSHA256 != "" && targetExists && targetSHA == tx.OldSHA256 && oldAbsentOrEmpty && tmpExists && tmpSHA == tx.NewSHA256 {
			if err := checkUpgradeRollbackMeta(); err != nil {
				return err
			}
			if err := persistRollback(); err != nil {
				return err
			}
			if err := removeVerifiedTmpPinned(root, tx.TmpName, tx.NewSHA256); err != nil {
				return err
			}
			return root.Remove(publishTxFile)
		}
		// Row 1b: fresh install rollback
		if tx.OldSHA256 == "" && !targetExists && tmpMatchesOrAbsent {
			if err := checkFreshRollbackMeta(); err != nil {
				return err
			}
			if err := persistRollback(); err != nil {
				return err
			}
			if tmpExists {
				if err := removeVerifiedTmpPinned(root, tx.TmpName, tx.NewSHA256); err != nil {
					return err
				}
			}
			return root.Remove(publishTxFile)
		}
		// Row 1c: Windows already moved old -> oldName before writing old_moved
		if tx.OldName != "" && tx.OldSHA256 != "" && !targetExists && oldExists && oldSHA == tx.OldSHA256 && tmpMatchesOrAbsent {
			if err := checkUpgradeRollbackMeta(); err != nil {
				return err
			}
			if err := persistRollback(); err != nil {
				return err
			}
			if err := root.Rename(tx.OldName, tx.TargetName); err != nil {
				return err
			}
			if tmpExists {
				if err := removeVerifiedTmpPinned(root, tx.TmpName, tx.NewSHA256); err != nil {
					return err
				}
			}
			return root.Remove(publishTxFile)
		}
		// Row 1d: POSIX atomic replace or fresh install completed before writing new_activated
		if tx.OldName == "" && targetExists && targetSHA == tx.NewSHA256 && !tmpExists {
			return rollForwardCommit()
		}
		// Row 1e: Windows upgrade, tmp missing, old absent, target still oldSha256
		if tx.OldName != "" && tx.OldSHA256 != "" && targetExists && targetSHA == tx.OldSHA256 && !oldExists && !tmpExists {
			if err := checkUpgradeRollbackMeta(); err != nil {
				return err
			}
			if err := persistRollback(); err != nil {
				return err
			}
			return root.Remove(publishTxFile)
		}

	case "old_moved":
		// Row 2a: target missing, old present -> restore old
		if !targetExists && oldExists && oldSHA == tx.OldSHA256 && tmpMatchesOrAbsent {
			if err := checkUpgradeRollbackMeta(); err != nil {
				return err
			}
			if err := persistRollback(); err != nil {
				return err
			}
			if err := root.Rename(tx.OldName, tx.TargetName); err != nil {
				return err
			}
			if tmpExists {
				if err := removeVerifiedTmpPinned(root, tx.TmpName, tx.NewSHA256); err != nil {
					return err
				}
			}
			return root.Remove(publishTxFile)
		}
		// Row 2b: Windows moved tmp -> target before writing new_activated -> roll forward
		if targetExists && targetSHA == tx.NewSHA256 && oldExists && oldSHA == tx.OldSHA256 && !tmpExists {
			return rollForwardCommit()
		}
		// Row 2c: already restored old -> target before writing rollback_pending
		if targetExists && targetSHA == tx.OldSHA256 && !oldExists && tmpMatchesOrAbsent {
			if err := checkUpgradeRollbackMeta(); err != nil {
				return err
			}
			if err := persistRollback(); err != nil {
				return err
			}
			if tmpExists {
				if err := removeVerifiedTmpPinned(root, tx.TmpName, tx.NewSHA256); err != nil {
					return err
				}
			}
			return root.Remove(publishTxFile)
		}

	case "new_activated":
		// Row 3a: target has newSha256 & tmp absent -> roll forward
		if targetExists && targetSHA == tx.NewSHA256 && !tmpExists && oldValidOrAbsent {
			return rollForwardCommit()
		}
		// Row 3b: Windows target missing, old present, tmp absent -> rollback_pending + restore old
		if tx.OldName != "" && tx.OldSHA256 != "" && !targetExists && oldExists && oldSHA == tx.OldSHA256 && !tmpExists {
			if err := checkUpgradeRollbackMeta(); err != nil {
				return err
			}
			if err := persistRollback(); err != nil {
				return err
			}
			if err := root.Rename(tx.OldName, tx.TargetName); err != nil {
				return err
			}
			return root.Remove(publishTxFile)
		}

	case "provenance_committed":
		// Row 4a: target matches newSha256 & metadata strictly matches (newSha256, newPublishGenId)
		if targetExists && targetSHA == tx.NewSHA256 && !tmpExists && oldValidOrAbsent {
			if !metaMatches(tx.NewSHA256, tx.NewPublishGenID) {
				return fmt.Errorf("%w: provenance_committed metadata mismatch", ErrUnrecoverablePublishTx)
			}
			return root.Remove(publishTxFile)
		}
	}

	return fmt.Errorf("%w: disk state does not match any valid recovery row (state=%q)", ErrUnrecoverablePublishTx, tx.State)
}

// ReplaceBinaryWithTx executes Steps 0..5 of the atomic transactional binary publish protocol.
// Callers MUST hold AcquirePublishLock and MUST have run RecoverInterruptedPublishTx before calling.
func ReplaceBinaryWithTx(params ReplaceBinaryTxParams) (ReplaceBinaryTxResult, error) {
	goos := params.GOOS
	if goos == "" {
		goos = runtime.GOOS
	}
	renameFn := params.RenameFn
	if renameFn == nil {
		renameFn = os.Rename
	}
	binDir := params.BinDir
	targetName := binaryNameForOS(goos)
	targetPath := filepath.Join(binDir, targetName)

	root, err := OpenPinnedRoot(binDir)
	if err != nil {
		return ReplaceBinaryTxResult{}, err
	}
	defer func() { _ = root.Close() }()

	// Step 0: Validate .agent-hud-gen-invalidated.json and normalize upgrade/fresh provenance preconditions.
	invalidatedSet, invErr := loadInvalidatedGenIDsPinned(root)
	if invErr != nil {
		return ReplaceBinaryTxResult{}, invErr
	}

	oldPubGen := params.OldPublishGenID
	danglingPubGen := ""

	if params.OldSHA256 != "" {
		// Upgrade path: re-verify metadata matches live target; if oldPubGen is invalidated, normalize to "" BEFORE prepared!
		liveMeta, metaExists, metaErr := inspectPinnedManagedMeta(root)
		if metaErr != nil || !metaExists || liveMeta.BinaryName != targetName || liveMeta.SHA256 != params.OldSHA256 {
			return ReplaceBinaryTxResult{}, fmt.Errorf("%w: upgrade target provenance mismatch", ErrUnrecoverablePublishTx)
		}
		oldPubGen = liveMeta.PublishGenID
		if oldPubGen != "" && invalidatedSet[oldPubGen] {
			liveMeta.PublishGenID = ""
			if err := writeManagedMetadataAtomic(binDir, liveMeta); err != nil {
				return ReplaceBinaryTxResult{}, err
			}
			oldPubGen = ""
			if params.CrashPoint == "after_normalize" {
				return ReplaceBinaryTxResult{}, errors.New("injected crash after_normalize")
			}
		}
	} else {
		// Fresh install path (target absent): verify dangling .agent-hud-managed.json.
		liveMeta, metaExists, metaErr := inspectPinnedManagedMeta(root)
		if metaErr != nil {
			return ReplaceBinaryTxResult{}, metaErr
		}
		if metaExists {
			if liveMeta.BinaryName != targetName {
				return ReplaceBinaryTxResult{}, fmt.Errorf("%w: dangling provenance binaryName mismatch (%q != %q)", ErrUnrecoverablePublishTx, liveMeta.BinaryName, targetName)
			}
			danglingPubGen = liveMeta.PublishGenID
			if err := root.Remove(managedBinaryMetadataFile); err != nil && !errors.Is(err, os.ErrNotExist) {
				return ReplaceBinaryTxResult{}, err
			}
		}
	}

	avoid := make([]string, 0, len(invalidatedSet)+2)
	for id := range invalidatedSet {
		avoid = append(avoid, id)
	}
	if oldPubGen != "" {
		avoid = append(avoid, oldPubGen)
	}
	if danglingPubGen != "" {
		avoid = append(avoid, danglingPubGen)
	}
	newPubGen, err := randomHex16(avoid...)
	if err != nil {
		return ReplaceBinaryTxResult{}, err
	}
	txID, err := randomHex16()
	if err != nil {
		return ReplaceBinaryTxResult{}, err
	}
	rand4, err := randomHexBytes(2)
	if err != nil {
		return ReplaceBinaryTxResult{}, err
	}

	nowSec := time.Now().Unix()
	pid := os.Getpid()
	tmpSuffix := ""
	oldName := ""
	if goos == "windows" {
		tmpSuffix = ".exe"
		if params.OldSHA256 != "" {
			oldName = fmt.Sprintf(".agent-hud.old.%d.%d.%s.exe", nowSec, pid, rand4)
		}
	}
	tmpName := fmt.Sprintf(".agent-hud.upd.%d.%d.%s%s", nowSec, pid, rand4, tmpSuffix)
	tmpPath := filepath.Join(binDir, tmpName)

	// Step 1: Write tmpName in binDir (0600 until synced), Sync+Close, chmod 0755 on POSIX, re-verify SHA-256.
	tmpF, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return ReplaceBinaryTxResult{}, err
	}
	if _, wErr := tmpF.Write(params.NewBytes); wErr != nil {
		_ = tmpF.Close()
		_ = os.Remove(tmpPath)
		return ReplaceBinaryTxResult{}, wErr
	}
	if sErr := tmpF.Sync(); sErr != nil {
		_ = tmpF.Close()
		_ = os.Remove(tmpPath)
		return ReplaceBinaryTxResult{}, sErr
	}
	if cErr := tmpF.Close(); cErr != nil {
		_ = os.Remove(tmpPath)
		return ReplaceBinaryTxResult{}, cErr
	}
	if runtime.GOOS != "windows" {
		if chErr := os.Chmod(tmpPath, 0o755); chErr != nil { //nolint:gosec // G302: executable CLI binary
			_ = os.Remove(tmpPath)
			return ReplaceBinaryTxResult{}, chErr
		}
	}
	verifySHA, _, vErr := fileSHA256(tmpPath)
	if vErr != nil || verifySHA != params.NewSHA256 {
		_ = os.Remove(tmpPath)
		if vErr == nil {
			vErr = errors.New("staged sibling binary SHA-256 verification failed")
		}
		return ReplaceBinaryTxResult{}, vErr
	}

	// Step 2: Persist tx(state = "prepared").
	tx := PublishTx{
		SchemaVersion:   1,
		TxID:            txID,
		PID:             pid,
		State:           "prepared",
		TargetName:      targetName,
		OldName:         oldName,
		TmpName:         tmpName,
		OldSHA256:       params.OldSHA256,
		NewSHA256:       params.NewSHA256,
		OldPublishGenID: oldPubGen,
		NewPublishGenID: newPubGen,
		NewVersion:      params.NewVersion,
		CreatedAtUnix:   nowSec,
	}
	if err := writePublishTxAtomic(binDir, tx); err != nil {
		_ = os.Remove(tmpPath)
		return ReplaceBinaryTxResult{}, err
	}
	if params.CrashPoint == "after_prepared" {
		return ReplaceBinaryTxResult{}, errors.New("injected crash after_prepared")
	}

	// Step 3 / Step 4: Rename(s)
	if oldName != "" {
		// Windows upgrade path: rename target -> oldName, record old_moved, rename tmpName -> target.
		oldPath := filepath.Join(binDir, oldName)
		if err := renameFn(targetPath, oldPath); err != nil {
			tx.State = "rollback_pending"
			if wErr := writePublishTxAtomic(binDir, tx); wErr == nil {
				if rmErr := removeVerifiedTmpPinned(root, tmpName, params.NewSHA256); rmErr == nil {
					_ = root.Remove(publishTxFile)
				}
			}
			return ReplaceBinaryTxResult{}, err
		}
		tx.State = "old_moved"
		if err := writePublishTxAtomic(binDir, tx); err != nil {
			return ReplaceBinaryTxResult{}, err
		}
		if params.CrashPoint == "after_old_moved" {
			return ReplaceBinaryTxResult{}, errors.New("injected crash after_old_moved")
		}
		if err := renameFn(tmpPath, targetPath); err != nil {
			// FIRST write rollback_pending before attempting rollback rename!
			tx.State = "rollback_pending"
			if wErr := writePublishTxAtomic(binDir, tx); wErr == nil {
				if rbErr := renameFn(oldPath, targetPath); rbErr == nil {
					if rmErr := removeVerifiedTmpPinned(root, tmpName, params.NewSHA256); rmErr == nil {
						_ = root.Remove(publishTxFile)
					}
				}
			}
			return ReplaceBinaryTxResult{}, err
		}
		if params.CrashPoint == "after_rename" {
			return ReplaceBinaryTxResult{}, errors.New("injected crash after_rename")
		}
		tx.State = "new_activated"
		if err := writePublishTxAtomic(binDir, tx); err != nil {
			return ReplaceBinaryTxResult{}, err
		}
	} else {
		// POSIX upgrade or fresh install: direct atomic rename tmpName -> target.
		if err := renameFn(tmpPath, targetPath); err != nil {
			tx.State = "rollback_pending"
			if wErr := writePublishTxAtomic(binDir, tx); wErr == nil {
				if rmErr := removeVerifiedTmpPinned(root, tmpName, params.NewSHA256); rmErr == nil {
					_ = root.Remove(publishTxFile)
				}
			}
			return ReplaceBinaryTxResult{}, err
		}
		if params.CrashPoint == "after_rename" {
			return ReplaceBinaryTxResult{}, errors.New("injected crash after_rename")
		}
		tx.State = "new_activated"
		if err := writePublishTxAtomic(binDir, tx); err != nil {
			return ReplaceBinaryTxResult{}, err
		}
	}

	// Step 5: Common provenance commit -> provenance_committed -> remove tx.
	if params.ProvenanceWriteHook != nil {
		if err := params.ProvenanceWriteHook(); err != nil {
			return ReplaceBinaryTxResult{}, err
		}
	}
	if err := writeManagedMetadataAtomic(binDir, ManagedBinaryMetadata{
		SchemaVersion:   1,
		BinaryName:      targetName,
		SHA256:          params.NewSHA256,
		InstalledAtUnix: time.Now().Unix(),
		PublishGenID:    newPubGen,
	}); err != nil {
		return ReplaceBinaryTxResult{}, err
	}
	tx.State = "provenance_committed"
	if err := writePublishTxAtomic(binDir, tx); err != nil {
		return ReplaceBinaryTxResult{}, err
	}
	if params.CrashPoint == "after_provenance" {
		return ReplaceBinaryTxResult{}, errors.New("injected crash after_provenance")
	}
	if err := root.Remove(publishTxFile); err != nil && !errors.Is(err, os.ErrNotExist) {
		return ReplaceBinaryTxResult{}, err
	}
	return ReplaceBinaryTxResult{
		NewPublishGenID: newPubGen,
		OldName:         oldName,
	}, nil
}

// parseOldOrUpdTimestampPID extracts (<ts>, <pid>, ok) from an OldBinaryNameRegex or UpdateTempNameRegex match.
func parseOldOrUpdTimestampPID(re *regexp.Regexp, name string) (ts int64, pid int, ok bool) {
	m := re.FindStringSubmatch(name)
	if len(m) < 3 {
		return 0, 0, false
	}
	tVal, err1 := strconv.ParseInt(m[1], 10, 64)
	pVal, err2 := strconv.Atoi(m[2])
	if err1 != nil || err2 != nil || pVal <= 0 {
		return 0, 0, false
	}
	return tVal, pVal, true
}

func parseLockTempPID(name string) (pid int, ok bool) {
	m := LockTempNameRegex.FindStringSubmatch(name)
	if len(m) < 2 {
		return 0, false
	}
	pVal, err := strconv.Atoi(m[1])
	if err != nil || pVal <= 0 {
		return 0, false
	}
	return pVal, true
}
