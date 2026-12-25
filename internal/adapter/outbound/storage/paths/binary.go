package paths

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/FlameMida/agent-hud/internal/domain/semver"
	"github.com/FlameMida/agent-hud/internal/port"
)

const (
	managedBinaryMetadataFile = ".agent-hud-managed.json"
	publishTxFile             = ".agent-hud-publish-tx.json"
	genInvalidatedFile        = ".agent-hud-gen-invalidated.json"
	maxGenInvalidatedBytes    = 65536
)

var (
	reModernPublishLock      = regexp.MustCompile(`^pid=([1-9][0-9]*)-modern-([0-9]+)-([0-9a-zA-Z]+)\r?\n$`)
	reLegacyShellPublishLock = regexp.MustCompile(`^pid=([1-9][0-9]*)\r?\n$`)
	reLegacyGoPublishLock    = regexp.MustCompile(`^([1-9][0-9]*)-([0-9]+)-([0-9]+)\r?\n$`)
	reOldBinaryName          = regexp.MustCompile(`^\.agent-hud\.old\.[0-9]+\.[0-9]+\.[0-9a-f]{4}\.exe$`)
	reUpdateTempNameUnix     = regexp.MustCompile(`^\.agent-hud\.upd\.[0-9]+\.[0-9]+\.[0-9a-f]{4}$`)
	reUpdateTempNameWin      = regexp.MustCompile(`^\.agent-hud\.upd\.[0-9]+\.[0-9]+\.[0-9a-f]{4}\.exe$`)
)

// ManagedBinaryMetadata records provenance for a stable binary installed by agent-hud or ensure-binary scripts.
type ManagedBinaryMetadata struct {
	SchemaVersion   int    `json:"schemaVersion"`
	BinaryName      string `json:"binaryName"`
	SHA256          string `json:"sha256"`
	InstalledAtUnix int64  `json:"installedAtUnix"`
	PublishGenID    string `json:"publishGenId,omitempty"`
}

// BinaryOption configures a BinaryManager instance.
type BinaryOption func(*BinaryManager)

// WithExecutablePathFn injects the current executable path resolver for tests.
func WithExecutablePathFn(fn func() (string, error)) BinaryOption {
	return func(m *BinaryManager) {
		m.execPathFn = fn
	}
}

// WithGOOS overrides the target OS used for shell guidance and binary naming in tests.
func WithGOOS(goos string) BinaryOption {
	return func(m *BinaryManager) {
		m.goos = goos
	}
}

// WithBinaryPathConfigurator injects the shared PathConfigurator into BinaryManager.
func WithBinaryPathConfigurator(pm port.PathConfigurator) BinaryOption {
	return func(m *BinaryManager) {
		m.pathMgr = pm
	}
}

// WithRenameFn overrides os.Rename inside ReplaceBinaryWithTx for fault-injection tests.
func WithRenameFn(fn func(oldpath, newpath string) error) BinaryOption {
	return func(m *BinaryManager) {
		m.renameFn = fn
	}
}

// WithVersionProbeFn overrides probing `<stableBin> --version` for deterministic tests.
func WithVersionProbeFn(fn func(ctx context.Context, binPath string) (string, error)) BinaryOption {
	return func(m *BinaryManager) {
		m.versionProbeFn = fn
	}
}

// WithProvenanceWriteHook injects a hook right before writing .agent-hud-managed.json in ReplaceBinaryWithTx.
func WithProvenanceWriteHook(fn func() error) BinaryOption {
	return func(m *BinaryManager) {
		m.provenanceWriteHook = fn
	}
}

// WithTxCrashPoint injects a deterministic crash at a named transaction checkpoint for tests.
func WithTxCrashPoint(point string) BinaryOption {
	return func(m *BinaryManager) {
		m.txCrashPoint = point
	}
}

// BinaryManager inspects and atomically installs the managed stable agent-hud binary.
type BinaryManager struct {
	execPathFn          func() (string, error)
	goos                string
	pathMgr             port.PathConfigurator
	renameFn            func(oldpath, newpath string) error
	versionProbeFn      func(ctx context.Context, binPath string) (string, error)
	provenanceWriteHook func() error
	txCrashPoint        string
}

var _ port.BinaryInstaller = (*BinaryManager)(nil)

// NewBinaryManager constructs a BinaryManager with optional overrides.
func NewBinaryManager(opts ...BinaryOption) *BinaryManager {
	m := &BinaryManager{}
	for _, opt := range opts {
		if opt != nil {
			opt(m)
		}
	}
	return m
}

func (m *BinaryManager) effectiveGOOS() string {
	if m != nil && strings.TrimSpace(m.goos) != "" {
		return strings.ToLower(strings.TrimSpace(m.goos))
	}
	return runtime.GOOS
}

func (m *BinaryManager) currentExecutablePath() (string, error) {
	if m != nil && m.execPathFn != nil {
		return m.execPathFn()
	}
	return os.Executable()
}

func binaryNameForOS(goos string) string {
	if goos == "windows" {
		return "agent-hud.exe"
	}
	return "agent-hud"
}

func stableBinaryPathForOS(env map[string]string, goos string) string {
	dd := DataDir(env)
	if strings.TrimSpace(dd) == "" {
		return ""
	}
	return filepath.Join(dd, "bin", binaryNameForOS(goos))
}

func isTestBinaryPath(p string) bool {
	base := strings.ToLower(filepath.Base(strings.TrimSpace(p)))
	return strings.HasSuffix(base, ".test") || strings.HasSuffix(base, ".test.exe")
}

func isExecutableRegularFile(path string, goos string) bool {
	if strings.TrimSpace(path) == "" {
		return false
	}
	fi, err := os.Stat(path)
	if err != nil || !fi.Mode().IsRegular() {
		return false
	}
	if goos != "windows" && runtime.GOOS != "windows" {
		return fi.Mode().Perm()&0o111 != 0
	}
	return true
}

func samePathOrFile(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	if canonicalPathKey(a) == canonicalPathKey(b) {
		return true
	}
	if fiA, errA := os.Stat(a); errA == nil {
		if fiB, errB := os.Stat(b); errB == nil && os.SameFile(fiA, fiB) {
			return true
		}
	}
	if evA, errA := filepath.EvalSymlinks(a); errA == nil {
		if evB, errB := filepath.EvalSymlinks(b); errB == nil {
			return canonicalPathKey(evA) == canonicalPathKey(evB)
		}
	}
	return false
}

func fileSHA256(path string) (string, []byte, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", nil, err
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), raw, nil
}

func detectShellAndGuidance(env map[string]string, goos string, stableDir string, stableDirInPath bool, pathShadowed bool) (string, string) {
	var shell string
	if goos == "windows" {
		shell = "powershell"
	} else {
		rawShell := strings.TrimSpace(envVal(env, "SHELL"))
		base := strings.ToLower(filepath.Base(rawShell))
		switch base {
		case "zsh", "bash", "fish":
			shell = base
		default:
			shell = "sh"
		}
	}
	if stableDir == "" || (stableDirInPath && !pathShadowed) {
		return shell, ""
	}
	switch shell {
	case "powershell":
		return shell, fmt.Sprintf(`$env:Path = "%s;$env:Path"`, stableDir)
	case "fish":
		return shell, fmt.Sprintf(`fish_add_path "%s"`, stableDir)
	case "zsh":
		return shell, fmt.Sprintf(`echo 'export PATH="%s:$PATH"' >> ~/.zshrc`, stableDir)
	case "bash":
		return shell, fmt.Sprintf(`echo 'export PATH="%s:$PATH"' >> ~/.bashrc`, stableDir)
	default:
		return shell, fmt.Sprintf(`export PATH="%s:$PATH"`, stableDir)
	}
}

func splitPathEnv(pathEnv string, goos string) []string {
	if pathEnv == "" {
		return nil
	}
	sep := string(os.PathListSeparator)
	if goos == "windows" && runtime.GOOS != "windows" && strings.Contains(pathEnv, ";") {
		sep = ";"
	}
	return strings.Split(pathEnv, sep)
}

func parseStrictPublishLockToken(token string) (pid int, isModern bool, ok bool) {
	if m := reModernPublishLock.FindStringSubmatch(token); m != nil {
		p, err := strconv.Atoi(m[1])
		if err == nil && p > 0 {
			return p, true, true
		}
		return 0, false, false
	}
	if m := reLegacyShellPublishLock.FindStringSubmatch(token); m != nil {
		p, err := strconv.Atoi(m[1])
		if err == nil && p > 0 {
			return p, false, true
		}
		return 0, false, false
	}
	if m := reLegacyGoPublishLock.FindStringSubmatch(token); m != nil {
		p, err := strconv.Atoi(m[1])
		if err == nil && p > 0 {
			return p, false, true
		}
		return 0, false, false
	}
	return 0, false, false
}

func validateGenInvalidatedReadOnly(binDir string) error {
	invPath := filepath.Join(binDir, genInvalidatedFile)
	fi, err := os.Lstat(invPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	if fi.Mode()&os.ModeSymlink != 0 || !fi.Mode().IsRegular() {
		return fmt.Errorf("%s is not a regular file", genInvalidatedFile)
	}
	if fi.Size() > maxGenInvalidatedBytes {
		return fmt.Errorf("%s exceeds %d bytes", genInvalidatedFile, maxGenInvalidatedBytes)
	}
	raw, err := os.ReadFile(invPath)
	if err != nil {
		return err
	}
	if len(raw) > maxGenInvalidatedBytes {
		return fmt.Errorf("%s exceeds %d bytes", genInvalidatedFile, maxGenInvalidatedBytes)
	}
	var doc struct {
		SchemaVersion            int      `json:"schemaVersion"`
		InvalidatedPublishGenIDs []string `json:"invalidatedPublishGenIds"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return err
	}
	if doc.SchemaVersion != 1 {
		return fmt.Errorf("invalid schemaVersion %d in %s", doc.SchemaVersion, genInvalidatedFile)
	}
	for _, id := range doc.InvalidatedPublishGenIDs {
		if !isHex16(id) {
			return fmt.Errorf("invalid publishGenId %q in %s", id, genInvalidatedFile)
		}
	}
	return nil
}

func validatePublishTxBasicReadOnly(binDir, goos string) (exists bool, err error) {
	txPath := filepath.Join(binDir, publishTxFile)
	fi, lErr := os.Lstat(txPath)
	if lErr != nil {
		if errors.Is(lErr, os.ErrNotExist) {
			return false, nil
		}
		return true, lErr
	}
	if fi.Mode()&os.ModeSymlink != 0 || !fi.Mode().IsRegular() {
		return true, fmt.Errorf("%s is not a regular file", publishTxFile)
	}
	raw, rErr := os.ReadFile(txPath)
	if rErr != nil {
		return true, rErr
	}
	var tx struct {
		SchemaVersion   int    `json:"schemaVersion"`
		TxID            string `json:"txId"`
		State           string `json:"state"`
		TargetName      string `json:"targetName"`
		OldName         string `json:"oldName"`
		TmpName         string `json:"tmpName"`
		OldSHA256       string `json:"oldSha256"`
		NewSHA256       string `json:"newSha256"`
		OldPublishGenID string `json:"oldPublishGenId"`
		NewPublishGenID string `json:"newPublishGenId"`
	}
	if err := json.Unmarshal(raw, &tx); err != nil {
		return true, err
	}
	if tx.SchemaVersion != 1 || !isHex16(tx.TxID) || !isHex16(tx.NewPublishGenID) {
		return true, errors.New("invalid tx schema or identifiers")
	}
	if tx.OldPublishGenID != "" && !isHex16(tx.OldPublishGenID) {
		return true, errors.New("invalid oldPublishGenId")
	}
	switch tx.State {
	case "prepared", "old_moved", "new_activated", "provenance_committed", "rollback_pending":
	default:
		return true, fmt.Errorf("unknown tx state %q", tx.State)
	}
	if tx.TargetName != binaryNameForOS(goos) {
		return true, fmt.Errorf("invalid targetName %q", tx.TargetName)
	}
	if goos == "windows" {
		if !reUpdateTempNameWin.MatchString(tx.TmpName) {
			return true, fmt.Errorf("invalid windows tmpName %q", tx.TmpName)
		}
		if tx.OldSHA256 != "" {
			if !reOldBinaryName.MatchString(tx.OldName) {
				return true, fmt.Errorf("invalid windows oldName %q", tx.OldName)
			}
		} else if tx.OldName != "" {
			return true, fmt.Errorf("unexpected oldName %q for fresh install", tx.OldName)
		}
	} else {
		if !reUpdateTempNameUnix.MatchString(tx.TmpName) {
			return true, fmt.Errorf("invalid posix tmpName %q", tx.TmpName)
		}
		if tx.OldName != "" {
			return true, fmt.Errorf("unexpected posix oldName %q", tx.OldName)
		}
	}
	if !isHex64(tx.NewSHA256) || (tx.OldSHA256 != "" && !isHex64(tx.OldSHA256)) {
		return true, errors.New("invalid tx sha256")
	}
	if tx.TargetName == tx.TmpName || (tx.OldName != "" && (tx.OldName == tx.TargetName || tx.OldName == tx.TmpName)) {
		return true, errors.New("tx filenames are not distinct")
	}
	return true, nil
}

// inspectPublishLockWarningReadOnly inspects binDir strictly read-only (zero locks, zero writes)
// for the three manual recovery boundaries:
// (1) unverifiable LockUnknown bin/agent-hud.lock (0-byte, truncated, symlink, dir, unknown PID);
// (2) legacy dead bin/agent-hud.lock coexisting with open .agent-hud-publish-tx.json, or corrupt tx;
// (3) corrupt/symlink/unreadable .agent-hud-gen-invalidated.json even when no lock or tx exists.
func inspectPublishLockWarningReadOnly(binDir, goos string) string {
	if binDir == "" {
		return ""
	}
	if _, err := os.Lstat(binDir); err != nil {
		return ""
	}

	txExists, txErr := validatePublishTxBasicReadOnly(binDir, goos)

	lockPath := filepath.Join(binDir, "agent-hud.lock")
	if fi, lErr := os.Lstat(lockPath); lErr == nil {
		if fi.Mode()&os.ModeSymlink != 0 || !fi.Mode().IsRegular() {
			return fmt.Sprintf("unverifiable publish lock at %s (symlink or non-regular file); confirm no active installer/updater is running and inspect manually", lockPath)
		}
		raw, rErr := os.ReadFile(lockPath)
		if rErr != nil {
			return fmt.Sprintf("unreadable publish lock at %s; inspect manually after confirming no active publisher", lockPath)
		}
		pid, isModern, ok := parseStrictPublishLockToken(string(raw))
		if !ok {
			return fmt.Sprintf("unverifiable or truncated publish lock at %s; confirm no active installer/updater is running and inspect manually before removing", lockPath)
		}
		liveness := pidProbeFn(pid)
		if liveness == LockUnknown {
			return fmt.Sprintf("publish lock at %s has unverifiable owner PID %d; inspect manually after confirming no active publisher", lockPath, pid)
		}
		if liveness == LockDead && !isModern && txExists {
			return fmt.Sprintf("legacy dead publish lock at %s coexists with %s; inspect and recover binary directory manually before publishing or uninstalling", lockPath, publishTxFile)
		}
	} else if !errors.Is(lErr, os.ErrNotExist) {
		return fmt.Sprintf("cannot inspect publish lock at %s; check permissions and recover manually", lockPath)
	}

	if txErr != nil {
		return fmt.Sprintf("corrupt or unrecoverable publish transaction %s (%v); inspect binary directory manually before retrying", filepath.Join(binDir, publishTxFile), txErr)
	}

	if invErr := validateGenInvalidatedReadOnly(binDir); invErr != nil {
		return fmt.Sprintf("corrupt or unreadable invalidated generation record %s (%v); inspect binary directory manually before publishing or uninstalling", filepath.Join(binDir, genInvalidatedFile), invErr)
	}

	return ""
}

// InspectBinary returns read-only status for the current and stable agent-hud binary.
func (m *BinaryManager) InspectBinary(version string, env map[string]string) port.BinaryStatus {
	goos := m.effectiveGOOS()
	binName := binaryNameForOS(goos)
	curPath, _ := m.currentExecutablePath()
	stablePath := stableBinaryPathForOS(env, goos)
	stableExists := isExecutableRegularFile(stablePath, goos)
	currentIsStable := stableExists && curPath != "" && samePathOrFile(curPath, stablePath)

	needsInstall := !stableExists
	if stableExists && !currentIsStable && curPath != "" && (m.execPathFn != nil || !isTestBinaryPath(curPath)) {
		srcSHA, _, err1 := fileSHA256(curPath)
		dstSHA, _, err2 := fileSHA256(stablePath)
		if err1 == nil && err2 == nil && srcSHA != dstSHA {
			needsInstall = true
		}
	}

	pathEnv := envVal(env, "PATH")
	if pathEnv == "" && goos == "windows" {
		pathEnv = envVal(env, "Path")
	}
	var stableDir string
	if stablePath != "" {
		stableDir = filepath.Dir(stablePath)
	}
	var (
		inPath          bool
		pathResolved    string
		stableDirInPath bool
	)
	for _, entry := range splitPathEnv(pathEnv, goos) {
		if entry == "" {
			continue
		}
		if stableDir != "" && samePathOrFile(entry, stableDir) {
			stableDirInPath = true
		}
		if pathResolved == "" {
			cand := filepath.Join(entry, binName)
			if isExecutableRegularFile(cand, goos) {
				pathResolved = cand
				inPath = true
			}
		}
	}

	pm := m.pathMgr
	if pm == nil {
		pm = NewPathManager(WithPathGOOS(goos))
	}
	pathRep := pm.InspectPath(env)
	_, pathManaged, _ := pm.SnapshotManagedPath(env)

	managedBinDirInPath := false
	if goos != "windows" {
		managedBinDirInPath = dirInPathEnv(env, goos, posixManagedBinDir(env))
	}
	managedSymlinkOK := pathRep.SymlinkAction == "ok"

	pathEffective := stableExists && inPath && stablePath != "" && samePathOrFile(pathResolved, stablePath)
	pathShadowed := stableExists && inPath && (stableDirInPath || managedBinDirInPath || managedSymlinkOK) && !pathEffective

	var pathConfigStatus string
	if goos == "windows" {
		pathConfigStatus = pathRep.WindowsPathAction
	} else if managedBinDirInPath {
		pathConfigStatus = "already_in_path"
	} else {
		pathConfigStatus = pathRep.RCAction
	}
	if isNoModifyPathEnv(env) && !pathManaged && pathConfigStatus == "missing" {
		pathConfigStatus = "opt_out"
	}

	pathTargets := make([]string, 0, len(pathRep.RCFiles)+1)
	if goos == "windows" {
		if pathRep.WindowsUserPath != "" && (pathConfigStatus == "configured" || pathManaged) {
			pathTargets = append(pathTargets, pathRep.WindowsUserPath)
		}
	} else {
		pathTargets = append(pathTargets, pathRep.RCFiles...)
	}

	shell, fallbackGuidance := detectShellAndGuidance(env, goos, stableDir, stableDirInPath, pathShadowed)
	var guidance string
	if pathEffective && !pathShadowed {
		guidance = ""
	} else if pathConfigStatus == "configured" && pathRep.ReloadRequired && pathRep.PathGuidance != "" {
		guidance = pathRep.PathGuidance
	} else {
		guidance = fallbackGuidance
	}

	publishLockWarning := inspectPublishLockWarningReadOnly(stableDir, goos)

	return port.BinaryStatus{
		Version:              version,
		CurrentPath:          curPath,
		StablePath:           stablePath,
		StableExists:         stableExists,
		CurrentIsStable:      currentIsStable,
		NeedsInstall:         needsInstall,
		InPath:               inPath,
		PathResolved:         pathResolved,
		StableDirInPath:      stableDirInPath,
		PathShadowed:         pathShadowed,
		PathEffective:        pathEffective,
		ManagedSymlinkPath:   pathRep.SymlinkPath,
		ManagedSymlinkStatus: pathRep.SymlinkAction,
		PathConfigManaged:    pathManaged,
		PathConfigStatus:     pathConfigStatus,
		PathConfigTargets:    pathTargets,
		PublishLockWarning:   publishLockWarning,
		Shell:                shell,
		PathGuidance:         guidance,
	}
}

// AcquireDataSharedLock acquires a transaction-wide shared OS-kernel lock on <DataDir>/lifecycle-data.flock.
func (m *BinaryManager) AcquireDataSharedLock(env map[string]string) (func(), error) {
	dd := DataDir(env)
	if strings.TrimSpace(dd) == "" {
		return nil, errors.New("data directory is empty")
	}
	if IsRepoOverlapDir(dd) {
		return nil, fmt.Errorf("refusing to lock repository checkout directory %s", dd)
	}
	lp := filepath.Join(dd, "lifecycle-data.flock")
	unlock, acquired, err := TryAcquireSharedLock(lp)
	if err != nil {
		return nil, err
	}
	if !acquired {
		return nil, port.ErrUninstallInProgress
	}
	return unlock, nil
}

func readManagedMetadata(metaPath string) (ManagedBinaryMetadata, bool) {
	raw, err := os.ReadFile(metaPath)
	if err != nil {
		return ManagedBinaryMetadata{}, false
	}
	var meta ManagedBinaryMetadata
	if err := json.Unmarshal(raw, &meta); err != nil {
		return ManagedBinaryMetadata{}, false
	}
	if meta.SchemaVersion != 1 || meta.BinaryName == "" || meta.SHA256 == "" {
		return ManagedBinaryMetadata{}, false
	}
	return meta, true
}

func writeManagedMetadataAtomic(binDir string, meta ManagedBinaryMetadata) error {
	data, err := json.Marshal(meta)
	if err != nil {
		return err
	}
	data = append(data, '\n')
	tmpPath := filepath.Join(binDir, fmt.Sprintf(".agent-hud.tmp.%d%d", os.Getpid(), time.Now().UnixNano()%1000000))
	if err := os.WriteFile(tmpPath, data, 0o600); err != nil {
		return err
	}
	metaPath := filepath.Join(binDir, managedBinaryMetadataFile)
	if err := os.Rename(tmpPath, metaPath); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return nil
}

func probeBinaryVersionBounded(ctx context.Context, binPath string) (string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	pctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(pctx, binPath, "--version")
	stdoutPipe, err := cmd.StdoutPipe()
	if err != nil {
		return "", err
	}
	if err := cmd.Start(); err != nil {
		return "", err
	}
	raw, _ := io.ReadAll(io.LimitReader(stdoutPipe, 1024))
	if err := cmd.Wait(); err != nil {
		return "", err
	}
	line := strings.TrimSpace(string(bytes.TrimSpace(raw)))
	if idx := strings.IndexByte(line, '\n'); idx >= 0 {
		line = strings.TrimSpace(line[:idx])
	}
	const prefix = "agent-hud "
	if !strings.HasPrefix(line, prefix) {
		return "", fmt.Errorf("unexpected --version output: %q", line)
	}
	return strings.TrimSpace(strings.TrimPrefix(line, prefix)), nil
}

func (m *BinaryManager) probeVersion(ctx context.Context, binPath string) (string, error) {
	if m != nil && m.versionProbeFn != nil {
		raw, err := m.versionProbeFn(ctx, binPath)
		if err != nil {
			return "", err
		}
		line := strings.TrimSpace(raw)
		if idx := strings.IndexByte(line, '\n'); idx >= 0 {
			line = strings.TrimSpace(line[:idx])
		}
		return strings.TrimSpace(strings.TrimPrefix(line, "agent-hud ")), nil
	}
	return probeBinaryVersionBounded(ctx, binPath)
}

// InstallToStable installs or updates the managed stable binary using the transactional publish protocol:
// unconditional repo-overlap rejection -> L1a (LOCK_SH) -> L1b (LOCK_SH) -> AcquirePublishLock ->
// RecoverInterruptedPublishTx -> target non-symlink/regular & managed provenance verification (fail-closed) ->
// SemVer anti-downgrade check -> ReplaceBinaryWithTx (new 16-hex publishGenId).
func (m *BinaryManager) InstallToStable(ctx context.Context, version string, env map[string]string) (port.BinaryInstallResult, error) {
	goos := m.effectiveGOOS()
	st := m.InspectBinary(version, env)
	res := port.BinaryInstallResult{
		BinaryStatus: st,
		SourcePath:   st.CurrentPath,
		TargetPath:   st.StablePath,
	}

	if err := ctx.Err(); err != nil {
		res.Action = "failed"
		res.Reason = "canceled"
		return res, err
	}

	dd, ddErr := ValidateDataDirEnv(env)
	if ddErr != nil || dd == "" || st.StablePath == "" {
		res.Action = "failed"
		res.Reason = "invalid_data_dir"
		if ddErr == nil {
			ddErr = errors.New("data directory is empty")
		}
		return res, ddErr
	}
	if IsRepoOverlapDir(dd) {
		res.Action = "failed"
		res.Reason = "repo_overlap"
		return res, fmt.Errorf("refusing to install binary into repository checkout directory %s", dd)
	}

	curPath, err := m.currentExecutablePath()
	if err != nil || strings.TrimSpace(curPath) == "" {
		res.Action = "failed"
		res.Reason = "resolve_executable_failed"
		if err == nil {
			err = errors.New("current executable path is empty")
		}
		return res, err
	}
	res.SourcePath = curPath

	// Default Go .test binary without injected override skips copy silently and keeps stablePath.
	if m.execPathFn == nil && isTestBinaryPath(curPath) {
		res.Action = "skipped"
		res.Reason = "test_binary"
		res.WiredBinaryPath = st.StablePath
		return res, nil
	}

	// Lock order: L1a (data) -> L1b (binary) -> AcquirePublishLock (publish.flock EX + compat agent-hud.lock).
	unlockData, err := m.AcquireDataSharedLock(env)
	if err != nil {
		res.Action = "failed"
		if errors.Is(err, port.ErrUninstallInProgress) {
			res.Reason = "uninstall_in_progress"
		} else {
			res.Reason = "lock_error"
		}
		return res, err
	}
	defer unlockData()

	binLockPath := LifecycleBinaryLockPath(env)
	unlockBin, binAcquired, err := TryAcquireSharedLock(binLockPath)
	if err != nil {
		res.Action = "failed"
		res.Reason = "lock_error"
		return res, err
	}
	if !binAcquired {
		res.Action = "failed"
		res.Reason = "uninstall_in_progress"
		return res, port.ErrUninstallInProgress
	}
	defer unlockBin()

	binDir := filepath.Dir(st.StablePath)
	if err := os.MkdirAll(binDir, 0o700); err != nil {
		res.Action = "failed"
		res.Reason = "mkdir_failed"
		return res, err
	}

	unlockPub, pubErr := AcquirePublishLock(binDir, 2*time.Second)
	if pubErr != nil {
		res.Action = "failed"
		switch {
		case errors.Is(pubErr, ErrPublishLockUnverifiable):
			res.Reason = "publish_lock_unverifiable"
		case errors.Is(pubErr, ErrUnrecoverablePublishTx):
			res.Reason = "unrecoverable_publish_tx"
		default:
			res.Reason = "publish_lock_busy"
		}
		return res, pubErr
	}
	defer unlockPub()

	if err := ctx.Err(); err != nil {
		res.Action = "failed"
		res.Reason = "canceled"
		return res, err
	}

	// Step 1 inside publish lock: unconditionally validate invalidated-gen and recover any interrupted tx.
	if recErr := RecoverInterruptedPublishTx(binDir, goos); recErr != nil {
		res.Action = "failed"
		res.Reason = "unrecoverable_publish_tx"
		return res, recErr
	}

	srcSHA, srcBytes, err := fileSHA256(curPath)
	if err != nil {
		res.Action = "failed"
		res.Reason = "read_source_failed"
		return res, err
	}

	binName := binaryNameForOS(goos)
	force := envVal(env, "AGENT_HUD_FORCE") == "1"
	existedBefore := false
	oldSHA := ""
	oldPubGen := ""

	// Step 2 inside publish lock: if target exists, verify non-symlink regular file + live managed provenance
	// BEFORE ever executing --version or writing a tx (even when AGENT_HUD_FORCE=1!).
	if fi, lErr := os.Lstat(st.StablePath); lErr == nil {
		existedBefore = true
		if fi.Mode()&os.ModeSymlink != 0 || !fi.Mode().IsRegular() {
			res.Action = "failed"
			res.Reason = "unmanaged_binary"
			return res, fmt.Errorf("refusing to overwrite non-regular or symlink target at %s", st.StablePath)
		}
		dstSHA, _, dErr := fileSHA256(st.StablePath)
		if dErr != nil {
			res.Action = "failed"
			res.Reason = "read_target_failed"
			return res, dErr
		}
		root, rErr := OpenPinnedRoot(binDir)
		if rErr != nil {
			res.Action = "failed"
			res.Reason = "open_bin_dir_failed"
			return res, rErr
		}
		liveMeta, metaExists, metaErr := inspectPinnedManagedMeta(root)
		_ = root.Close()
		if metaErr != nil || !metaExists || liveMeta.BinaryName != binName || liveMeta.SHA256 != dstSHA {
			res.Action = "failed"
			res.Reason = "unmanaged_binary"
			return res, fmt.Errorf("refusing to overwrite unmanaged binary at %s", st.StablePath)
		}

		// Idempotent same-SHA short-circuit when not forced.
		if !force && dstSHA == srcSHA {
			res.BinaryStatus = m.InspectBinary(version, env)
			res.Action = "up_to_date"
			res.WiredBinaryPath = st.StablePath
			return res, nil
		}

		// Lock-internal anti-downgrade check (only after provenance verified!).
		if !force {
			if diskVer, vErr := m.probeVersion(ctx, st.StablePath); vErr == nil {
				if cmp, comparable := semver.Compare(diskVer, version); comparable && cmp > 0 {
					res.BinaryStatus = m.InspectBinary(version, env)
					res.Action = "up_to_date"
					res.Reason = "newer_stable_preserved"
					res.WiredBinaryPath = st.StablePath
					return res, nil
				}
			}
		}

		oldSHA = dstSHA
		oldPubGen = liveMeta.PublishGenID
	} else if !errors.Is(lErr, os.ErrNotExist) {
		res.Action = "failed"
		res.Reason = "stat_target_failed"
		return res, lErr
	}

	// Step 3: Transactional publish with Windows rename-aside & new 16-hex publishGenId.
	if _, txErr := ReplaceBinaryWithTx(ReplaceBinaryTxParams{
		BinDir:              binDir,
		GOOS:                goos,
		NewBytes:            srcBytes,
		NewSHA256:           srcSHA,
		NewVersion:          version,
		OldSHA256:           oldSHA,
		OldPublishGenID:     oldPubGen,
		RenameFn:            m.renameFn,
		ProvenanceWriteHook: m.provenanceWriteHook,
		CrashPoint:          m.txCrashPoint,
	}); txErr != nil {
		res.Action = "failed"
		if errors.Is(txErr, ErrUnrecoverablePublishTx) {
			res.Reason = "unrecoverable_publish_tx"
		} else {
			res.Reason = "publish_tx_failed"
		}
		return res, txErr
	}

	res.BinaryStatus = m.InspectBinary(version, env)
	if existedBefore {
		res.Action = "updated"
	} else {
		res.Action = "installed"
	}
	res.WiredBinaryPath = st.StablePath
	return res, nil
}

// CleanupStaleOldBinaries safely removes dead-PID or expired Windows rename-aside .old files
// under L1a -> L1b -> AcquirePublishLock, strictly refusing removal if any tx is open/unrecoverable
// or the stable binary is missing or fails managed provenance verification.
func (m *BinaryManager) CleanupStaleOldBinaries(env map[string]string) ([]string, error) {
	goos := m.effectiveGOOS()
	dd := DataDir(env)
	if dd == "" || IsRepoOverlapDir(dd) {
		return nil, nil
	}
	binDir := filepath.Join(dd, "bin")
	if fi, err := os.Lstat(binDir); err != nil || !fi.IsDir() {
		return nil, nil
	}

	unlockData, err := m.AcquireDataSharedLock(env)
	if err != nil {
		return nil, err
	}
	defer unlockData()

	unlockBin, acq, err := TryAcquireSharedLock(LifecycleBinaryLockPath(env))
	if err != nil {
		return nil, err
	}
	if !acq {
		return nil, port.ErrUninstallInProgress
	}
	defer unlockBin()

	unlockPub, pubErr := AcquirePublishLock(binDir, 50*time.Millisecond)
	if pubErr != nil {
		if errors.Is(pubErr, ErrPublishLockBusy) {
			return nil, nil
		}
		return nil, pubErr
	}
	defer unlockPub()

	if recErr := RecoverInterruptedPublishTx(binDir, goos); recErr != nil {
		return nil, recErr
	}
	// Never remove .old if tx still exists or stable binary does not exist & match provenance!
	if _, txErr := os.Lstat(filepath.Join(binDir, publishTxFile)); !errors.Is(txErr, os.ErrNotExist) {
		return nil, nil
	}
	stablePath := filepath.Join(binDir, binaryNameForOS(goos))
	fi, lErr := os.Lstat(stablePath)
	if lErr != nil || fi.Mode()&os.ModeSymlink != 0 || !fi.Mode().IsRegular() {
		return nil, nil
	}
	liveSHA, _, sErr := fileSHA256(stablePath)
	if sErr != nil {
		return nil, nil
	}
	root, oErr := OpenPinnedRoot(binDir)
	if oErr != nil {
		return nil, oErr
	}
	defer func() { _ = root.Close() }()

	meta, metaExists, metaErr := inspectPinnedManagedMeta(root)
	if metaErr != nil || !metaExists || meta.BinaryName != binaryNameForOS(goos) || meta.SHA256 != liveSHA {
		return nil, nil
	}

	entries, err := ReadPinnedDirEntries(root)
	if err != nil {
		return nil, err
	}
	nowUnix := time.Now().Unix()
	var removed []string
	for _, ent := range entries {
		name := ent.Name()
		ts, pid, ok := parseOldOrUpdTimestampPID(OldBinaryNameRegex, name)
		if !ok {
			continue
		}
		liveness := pidProbeFn(pid)
		if liveness == LockAlive {
			continue
		}
		if liveness == LockUnknown && nowUnix-ts < 60 {
			continue
		}
		efi, eErr := root.Lstat(name)
		if eErr != nil || efi.Mode()&os.ModeSymlink != 0 || !efi.Mode().IsRegular() {
			continue
		}
		if rmErr := root.Remove(name); rmErr == nil {
			removed = append(removed, filepath.Join(binDir, name))
		}
	}
	return removed, nil
}

// VerifyStableBinaryIdentityLocked verifies under caller-held L1a/L1b/publish.flock that the
// stable binary in binDir is a non-symlink regular file whose live SHA-256 and managed provenance
// both strictly match expectedSHA256.
func VerifyStableBinaryIdentityLocked(binDir, goos, expectedSHA256 string) (bool, error) {
	if strings.TrimSpace(binDir) == "" {
		return false, errors.New("bin directory is empty")
	}
	wantSHA := strings.ToLower(strings.TrimSpace(expectedSHA256))
	if !isHex64(wantSHA) {
		return false, errors.New("invalid expected SHA-256")
	}
	if goos == "" {
		goos = runtime.GOOS
	}
	binName := binaryNameForOS(goos)
	root, err := OpenPinnedRoot(binDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return false, err
	}
	defer func() { _ = root.Close() }()

	exists, liveSHA, err := inspectPinnedTxRegularFile(root, binName)
	if err != nil || !exists || liveSHA != wantSHA {
		return false, nil
	}
	meta, metaExists, metaErr := inspectPinnedManagedMeta(root)
	if metaErr != nil || !metaExists || meta.BinaryName != binName || !strings.EqualFold(meta.SHA256, wantSHA) {
		return false, nil
	}
	return true, nil
}

// CheckUpdateEligibility performs a fast read-only check verifying DataDir is absolute, non-repo,
// and the stable slot holds a regular non-symlink binary matching .agent-hud-managed.json.
func (m *BinaryManager) CheckUpdateEligibility(env map[string]string) (string, bool) {
	goos := m.effectiveGOOS()
	dd, err := ValidateDataDirEnv(env)
	if err != nil || strings.TrimSpace(dd) == "" {
		return "invalid_data_dir", false
	}
	if IsRepoOverlapDir(dd) {
		return "repo_overlap", false
	}
	binDir := filepath.Join(dd, "bin")
	binName := binaryNameForOS(goos)
	stablePath := filepath.Join(binDir, binName)

	fi, lErr := os.Lstat(stablePath)
	if lErr != nil {
		if errors.Is(lErr, os.ErrNotExist) {
			return "stable_binary_missing", false
		}
		return "unmanaged_binary", false
	}
	if fi.Mode()&os.ModeSymlink != 0 || !fi.Mode().IsRegular() {
		return "unmanaged_binary", false
	}
	liveSHA, _, sErr := fileSHA256(stablePath)
	if sErr != nil {
		return "unmanaged_binary", false
	}
	meta, ok := readManagedMetadata(filepath.Join(binDir, managedBinaryMetadataFile))
	if !ok || meta.BinaryName != binName || !strings.EqualFold(meta.SHA256, liveSHA) {
		return "unmanaged_binary", false
	}
	return "", true
}

// CommitStagedBinary executes Stage 2 self-update commit strictly inside all five two-tier acyclic locks:
// L1a (LOCK_SH) -> L1b (LOCK_SH) -> AcquireUpdateLock (0ms L2 LOCK_SH + 2s update.flock LOCK_EX) ->
// bin/agent-hud-publish.flock EX + compat bin/agent-hud.lock ->
// RecoverInterruptedPublishTx -> VerifyAttempt -> Lstat + regular + managed provenance re-check ->
// <stableBin> --version -> SemVer anti-downgrade -> stream copy & SHA-256 verify ->
// ReplaceBinaryWithTx -> pinned stage cleanup -> OnCommitted.
func (m *BinaryManager) CommitStagedBinary(ctx context.Context, req port.BinaryCommitRequest) (port.BinaryCommitResult, error) {
	goos := m.effectiveGOOS()
	res := port.BinaryCommitResult{Action: "failed"}

	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		res.Reason = "canceled"
		return res, err
	}
	dd, ddErr := ValidateDataDirEnv(req.Env)
	if ddErr != nil || strings.TrimSpace(dd) == "" {
		res.Reason = "invalid_data_dir"
		if ddErr == nil {
			ddErr = errors.New("data directory is empty")
		}
		return res, ddErr
	}
	if IsRepoOverlapDir(dd) {
		res.Reason = "repo_overlap"
		return res, fmt.Errorf("refusing to update binary inside repository checkout (%s)", dd)
	}
	wantSHA := strings.ToLower(strings.TrimSpace(req.ExpectedSHA256))
	if !isHex64(wantSHA) {
		res.Reason = "invalid_sha256"
		return res, errors.New("expected SHA-256 is invalid")
	}

	binDir := filepath.Join(dd, "bin")
	binName := binaryNameForOS(goos)
	stablePath := filepath.Join(binDir, binName)
	res.StablePath = stablePath

	// Lock 1: L1a (LOCK_SH, 0ms)
	unlockData, acqData, err := TryAcquireSharedLock(LifecycleDataLockPath(req.Env))
	if err != nil {
		res.Reason = "lock_error"
		return res, err
	}
	if !acqData {
		res.Reason = "uninstall_in_progress"
		return res, port.ErrUninstallInProgress
	}
	defer unlockData()

	// Lock 2: L1b (LOCK_SH, 0ms)
	unlockBin, acqBin, err := TryAcquireSharedLock(LifecycleBinaryLockPath(req.Env))
	if err != nil {
		res.Reason = "lock_error"
		return res, err
	}
	if !acqBin {
		res.Reason = "uninstall_in_progress"
		return res, port.ErrUninstallInProgress
	}
	defer unlockBin()

	// Lock 3 & 4: L2 (LOCK_SH, 0ms) + update.flock (LOCK_EX, 2s bounded poll) via caller callback.
	if req.AcquireUpdateLock != nil {
		unlockUpd, acqUpd, uErr := req.AcquireUpdateLock()
		if uErr != nil {
			if errors.Is(uErr, port.ErrUninstallInProgress) {
				res.Reason = "uninstall_in_progress"
			} else {
				res.Reason = "lock_error"
			}
			return res, uErr
		}
		if !acqUpd {
			res.Reason = "update_lock_busy"
			return res, errors.New("update lock busy")
		}
		defer unlockUpd()
	}

	// Lock 5: bin/agent-hud-publish.flock EX + compat bin/agent-hud.lock (2s wait budget).
	unlockPub, pubErr := AcquirePublishLock(binDir, 2*time.Second)
	if pubErr != nil {
		switch {
		case errors.Is(pubErr, ErrPublishLockBusy):
			res.Reason = "publish_lock_busy"
		case errors.Is(pubErr, ErrPublishLockUnverifiable):
			res.Reason = "publish_lock_unverifiable"
		case errors.Is(pubErr, ErrUnrecoverablePublishTx):
			res.Reason = "unrecoverable_publish_tx"
		default:
			res.Reason = "lock_error"
		}
		return res, pubErr
	}
	defer unlockPub()

	// Step A: Recover interrupted publish tx BEFORE anything else!
	if recErr := RecoverInterruptedPublishTx(binDir, goos); recErr != nil {
		res.Reason = "unrecoverable_publish_tx"
		return res, recErr
	}

	// Step B: VerifyAttempt (matches AttemptID + StagedPath + StagedArchivePath).
	if req.VerifyAttempt != nil {
		ok, vErr := req.VerifyAttempt()
		if vErr != nil {
			res.Reason = "verify_attempt_failed"
			return res, vErr
		}
		if !ok {
			res.Action = "skipped"
			res.Reason = "attempt_superseded"
			return res, nil
		}
	}

	// Step C: Re-verify target slot under locks (Lstat non-symlink regular + non-repo + .agent-hud-managed.json live SHA-256)!
	// ZERO --version exec and ZERO overwrite on unmanaged/replaced target!
	if IsRepoOverlapDir(dd) {
		res.Reason = "repo_overlap"
		return res, fmt.Errorf("refusing to update binary inside repository checkout (%s)", dd)
	}
	tfi, tErr := os.Lstat(stablePath)
	if tErr != nil {
		if errors.Is(tErr, os.ErrNotExist) {
			res.Reason = "stable_binary_missing"
		} else {
			res.Reason = "unmanaged_binary"
		}
		return res, fmt.Errorf("stable binary check failed: %w", tErr)
	}
	if tfi.Mode()&os.ModeSymlink != 0 || !tfi.Mode().IsRegular() {
		res.Reason = "unmanaged_binary"
		return res, fmt.Errorf("refusing to overwrite symlink or non-regular stable binary %s", stablePath)
	}
	oldSHA, _, oldErr := fileSHA256(stablePath)
	if oldErr != nil {
		res.Reason = "unmanaged_binary"
		return res, oldErr
	}
	liveMeta, metaOK := readManagedMetadata(filepath.Join(binDir, managedBinaryMetadataFile))
	if !metaOK || liveMeta.BinaryName != binName || !strings.EqualFold(liveMeta.SHA256, oldSHA) {
		res.Reason = "unmanaged_binary"
		return res, errors.New("refusing to execute or overwrite unmanaged binary without matching .agent-hud-managed.json")
	}

	// Step D: Probe <stableBin> --version (now verified managed!)
	diskVer, vErr := m.probeVersion(ctx, stablePath)
	if vErr == nil {
		res.PreviousVersion = diskVer
		// Step E: SemVer anti-downgrade check!
		if cmp, ok := semver.Compare(diskVer, req.TargetVersion); ok && cmp >= 0 {
			res.Action = "up_to_date"
			res.Reason = "already_up_to_date"
			return res, nil
		}
	}

	// Step F: Read staged binary (non-symlink regular) and verify live SHA-256 == req.ExpectedSHA256.
	sfi, sErr := os.Lstat(req.StagedPath)
	if sErr != nil || sfi.Mode()&os.ModeSymlink != 0 || !sfi.Mode().IsRegular() {
		res.Reason = "staged_binary_invalid"
		if sErr == nil {
			sErr = errors.New("staged binary is not a regular file")
		}
		return res, sErr
	}
	stagedSHA, stagedBytes, readErr := fileSHA256(req.StagedPath)
	if readErr != nil || stagedSHA != wantSHA {
		res.Reason = "staged_sha_mismatch"
		if readErr == nil {
			readErr = fmt.Errorf("staged binary SHA-256 mismatch (expected=%s actual=%s)", wantSHA, stagedSHA)
		}
		return res, readErr
	}

	// Step G: Transactional publish (sibling .agent-hud.upd.* + 5-state tx + new 16-hex publishGenId).
	_, txErr := ReplaceBinaryWithTx(ReplaceBinaryTxParams{
		BinDir:              binDir,
		GOOS:                goos,
		NewBytes:            stagedBytes,
		NewSHA256:           wantSHA,
		NewVersion:          req.TargetVersion,
		OldSHA256:           oldSHA,
		OldPublishGenID:     liveMeta.PublishGenID,
		RenameFn:            m.renameFn,
		ProvenanceWriteHook: m.provenanceWriteHook,
		CrashPoint:          m.txCrashPoint,
	})
	if txErr != nil {
		res.Reason = "publish_tx_failed"
		return res, txErr
	}

	// Step H: Inside locks, clean StagedArchivePath & StagedPath via pinned <CacheDir>/update-stage/ root!
	cacheDir := CacheDir(req.Env)
	stageDir := ""
	if strings.TrimSpace(cacheDir) != "" {
		stageDir = filepath.Join(cacheDir, "update-stage")
	} else if req.StagedPath != "" {
		stageDir = filepath.Dir(req.StagedPath)
	}
	if stageDir != "" {
		res.CleanupErr = removeVerifiedStagedFilesPinned(stageDir, req.StagedArchivePath, req.StagedPath)
	}

	// Step I: OnCommitted (clear pendingAttempt & save update.json while still holding all 5 locks).
	// Failure does NOT roll back the already-committed binary!
	if req.OnCommitted != nil {
		res.StateSaveErr = req.OnCommitted()
	}

	res.Action = "updated"
	res.Reason = ""
	res.CommittedSHA256 = wantSHA
	return res, nil
}

func removeVerifiedStagedFilesPinned(stageDir string, pathsToRemove ...string) error {
	root, err := OpenPinnedRoot(stageDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	defer func() { _ = root.Close() }()

	canonStage, err := ResolveCanonicalTarget(stageDir)
	if err != nil {
		canonStage = filepath.Clean(stageDir)
	}
	var firstErr error
	for _, p := range pathsToRemove {
		if strings.TrimSpace(p) == "" {
			continue
		}
		parent := filepath.Dir(p)
		if canonParent, pErr := ResolveCanonicalTarget(parent); pErr == nil {
			if canonicalPathKey(canonParent) != canonicalPathKey(canonStage) {
				continue
			}
		} else if canonicalPathKey(parent) != canonicalPathKey(canonStage) {
			continue
		}
		base := filepath.Base(p)
		if !UpdateStageFileRegex.MatchString(base) {
			continue
		}
		fi, lErr := root.Lstat(base)
		if lErr != nil {
			if errors.Is(lErr, os.ErrNotExist) {
				continue
			}
			if firstErr == nil {
				firstErr = lErr
			}
			continue
		}
		if fi.Mode()&os.ModeSymlink != 0 || !fi.Mode().IsRegular() {
			continue
		}
		if rmErr := root.Remove(base); rmErr != nil && !errors.Is(rmErr, os.ErrNotExist) {
			if firstErr == nil {
				firstErr = rmErr
			}
		}
	}
	return firstErr
}
