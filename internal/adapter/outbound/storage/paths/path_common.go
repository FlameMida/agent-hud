package paths

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/FlameMida/agent-hud/internal/port"
)

const (
	managedPathMetadataFile = ".agent-hud-path-managed.json"
	publishFlockFile        = "agent-hud-publish.flock"
	rcMarkerStart           = "# >>> agent-hud >>>"
	rcMarkerEnd             = "# <<< agent-hud <<<"

	// WinRegSZ matches Windows registry.SZ (REG_SZ).
	WinRegSZ uint32 = 1
	// WinRegExpandSZ matches Windows registry.EXPAND_SZ (REG_EXPAND_SZ).
	WinRegExpandSZ uint32 = 2
)

// WinEnvPathStore abstracts Windows HKCU\Environment\Path access and WM_SETTINGCHANGE broadcasts.
type WinEnvPathStore interface {
	ReadUserPath() (value string, valueType uint32, exists bool, err error)
	WriteUserPath(value string, valueType uint32) error
	BroadcastEnvChange(ctx context.Context) (sent bool, err error)
}

// MemoryWinEnvPathStore is an in-memory WinEnvPathStore for deterministic cross-platform tests.
type MemoryWinEnvPathStore struct {
	mu             sync.Mutex
	Value          string
	ValueType      uint32
	Exists         bool
	ReadErr        error
	WriteErr       error
	BroadcastCount int
	OnBroadcast    func(ctx context.Context) (bool, error)
}

// NewMemoryWinEnvPathStore constructs an in-memory Windows HKCU\Environment\Path store.
func NewMemoryWinEnvPathStore(initial string, valueType uint32) *MemoryWinEnvPathStore {
	return &MemoryWinEnvPathStore{
		Value:     initial,
		ValueType: valueType,
		Exists:    initial != "" || valueType != 0,
	}
}

func (m *MemoryWinEnvPathStore) ReadUserPath() (string, uint32, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.ReadErr != nil {
		return "", 0, false, m.ReadErr
	}
	return m.Value, m.ValueType, m.Exists, nil
}

func (m *MemoryWinEnvPathStore) WriteUserPath(value string, valueType uint32) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.WriteErr != nil {
		return m.WriteErr
	}
	m.Value = value
	m.ValueType = valueType
	m.Exists = true
	return nil
}

func (m *MemoryWinEnvPathStore) BroadcastEnvChange(ctx context.Context) (bool, error) {
	m.mu.Lock()
	m.BroadcastCount++
	cb := m.OnBroadcast
	m.mu.Unlock()
	if cb != nil {
		return cb(ctx)
	}
	return true, nil
}

type managedPathMetadata struct {
	SchemaVersion      int                     `json:"schemaVersion"`
	InstallGenID       string                  `json:"installGenId"`
	BinarySHA256       string                  `json:"binarySha256"`
	BinaryPublishGenID string                  `json:"binaryPublishGenId,omitempty"`
	GOOS               string                  `json:"goos"`
	SymlinkPath        string                  `json:"symlinkPath,omitempty"`
	SymlinkTarget      string                  `json:"symlinkTarget,omitempty"`
	RCFiles            []port.FrozenRCEntry    `json:"rcFiles"`
	WindowsUserPath    *port.FrozenWindowsPath `json:"windowsUserPath,omitempty"`
	UpdatedAtUnix      int64                   `json:"updatedAtUnix"`
}

// PathOption configures PathManager.
type PathOption func(*PathManager)

// WithPathGOOS overrides runtime.GOOS for cross-platform path logic in tests.
func WithPathGOOS(goos string) PathOption {
	return func(m *PathManager) { m.goos = goos }
}

// WithWinEnvPathStore injects a Windows HKCU\Environment\Path store (used for memory stores in tests).
func WithWinEnvPathStore(store WinEnvPathStore) PathOption {
	return func(m *PathManager) { m.winStore = store }
}

// WithDisallowRealWindowsRegistry fails closed if code attempts to touch the real Windows registry.
func WithDisallowRealWindowsRegistry() PathOption {
	return func(m *PathManager) { m.disallowRealWinReg = true }
}

// WithBeforeSymlinkRemoveHook injects a test hook immediately before final symlink verification & root.Remove.
func WithBeforeSymlinkRemoveHook(fn func(symlinkPath string)) PathOption {
	return func(m *PathManager) { m.beforeSymlinkRemoveHook = fn }
}

// WithBeforeRCCommitHook injects a test hook after temp RC Sync+Close and immediately before final verification & root.Rename.
func WithBeforeRCCommitHook(fn func(rcPath string)) PathOption {
	return func(m *PathManager) { m.beforeRCCommitHook = fn }
}

// WithBeforeMetaWriteHook injects a test hook immediately before writing .agent-hud-path-managed.json.
func WithBeforeMetaWriteHook(fn func() error) PathOption {
	return func(m *PathManager) { m.beforeMetaWriteHook = fn }
}

// PathManager is the single Go authority for cross-platform user-level PATH integration and cleanup.
type PathManager struct {
	goos                    string
	winStore                WinEnvPathStore
	disallowRealWinReg      bool
	beforeSymlinkRemoveHook func(symlinkPath string)
	beforeRCCommitHook      func(rcPath string)
	beforeMetaWriteHook     func() error
}

var _ port.PathConfigurator = (*PathManager)(nil)

// NewPathManager constructs a PathManager with optional overrides.
func NewPathManager(opts ...PathOption) *PathManager {
	m := &PathManager{}
	for _, opt := range opts {
		if opt != nil {
			opt(m)
		}
	}
	return m
}

func (m *PathManager) effectiveGOOS() string {
	if m != nil && strings.TrimSpace(m.goos) != "" {
		return strings.ToLower(strings.TrimSpace(m.goos))
	}
	return runtime.GOOS
}

func (m *PathManager) resolveWinStore() (WinEnvPathStore, error) {
	if m != nil && m.winStore != nil {
		return m.winStore, nil
	}
	if m != nil && m.disallowRealWinReg {
		return nil, errors.New("real Windows registry access is disallowed by test guard")
	}
	st := defaultWinEnvPathStore()
	if st == nil {
		return nil, errors.New("windows registry store unavailable on non-windows host")
	}
	return st, nil
}

func isNoModifyPathEnv(env map[string]string) bool {
	v := strings.ToLower(strings.TrimSpace(envVal(env, "AGENT_HUD_NO_MODIFY_PATH")))
	switch v {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}

func detectPathShell(env map[string]string, goos string) string {
	if goos == "windows" {
		return "powershell"
	}
	rawShell := strings.TrimSpace(envVal(env, "SHELL"))
	base := strings.ToLower(filepath.Base(rawShell))
	switch base {
	case "zsh", "bash", "fish":
		return base
	default:
		return "sh"
	}
}

func isHex16(s string) bool {
	if len(s) != 16 {
		return false
	}
	for i := 0; i < 16; i++ {
		c := s[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

func isHex64(s string) bool {
	if len(s) != 64 {
		return false
	}
	for i := 0; i < 64; i++ {
		c := s[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

func randomHex16(avoid ...string) (string, error) {
	avoidSet := make(map[string]struct{}, len(avoid))
	for _, a := range avoid {
		if a != "" {
			avoidSet[a] = struct{}{}
		}
	}
	for i := 0; i < 16; i++ {
		var buf [8]byte
		if _, err := rand.Read(buf[:]); err != nil {
			return "", err
		}
		cand := hex.EncodeToString(buf[:])
		if _, collision := avoidSet[cand]; !collision {
			return cand, nil
		}
	}
	return "", errors.New("failed to generate unique 16-hex identifier")
}

func sha256HexBytes(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func newBasePathReport(op, goos, shell, stablePath string) port.PathConfigReport {
	return port.PathConfigReport{
		Operation:       op,
		GOOS:            goos,
		Shell:           shell,
		StablePath:      stablePath,
		RCFiles:         []string{},
		PreservedPaths:  []string{},
		ManualFollowups: []string{},
	}
}

func localAppDataOrProfile(env map[string]string) string {
	if local := envVal(env, "LOCALAPPDATA"); local != "" {
		return local
	}
	return HomeDir(env)
}

func pathSharedLockPath(env map[string]string, goos string) (string, error) {
	if goos == "windows" {
		base := localAppDataOrProfile(env)
		if base == "" {
			return "", errors.New("cannot resolve Windows user profile directory for PATH lock")
		}
		return filepath.Join(base, "agent-hud", "path-user.lock"), nil
	}
	home := HomeDir(env)
	if home == "" {
		return "", errors.New("cannot resolve HOME directory for PATH lock")
	}
	return filepath.Join(home, ".local", "state", "agent-hud", "path-home.lock"), nil
}

func acquireFlockWithWait(ctx context.Context, lockPath string, maxWait time.Duration) (func(), bool, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if maxWait < 0 {
		maxWait = 0
	}
	deadline := time.Now().Add(maxWait)
	for {
		u, acq, err := TryAcquireFileLock(lockPath)
		if err != nil {
			return nil, false, err
		}
		if acq {
			return u, true, nil
		}
		if time.Now().After(deadline) {
			return nil, false, nil
		}
		select {
		case <-ctx.Done():
			return nil, false, ctx.Err()
		case <-time.After(5 * time.Millisecond):
		}
	}
}

func acquirePathLocks(ctx context.Context, env map[string]string, goos, dataDir, binDir string, needBinLocks bool) (func(), error) {
	var unlocks []func()
	release := func() {
		for i := len(unlocks) - 1; i >= 0; i-- {
			unlocks[i]()
		}
	}

	if dataDir != "" {
		l1aPath := filepath.Join(dataDir, "lifecycle-data.flock")
		u, acq, err := TryAcquireSharedLock(l1aPath)
		if err != nil {
			release()
			return nil, err
		}
		if !acq {
			release()
			return nil, port.ErrUninstallInProgress
		}
		unlocks = append(unlocks, u)
	}

	if needBinLocks && binDir != "" {
		l1bPath := filepath.Join(binDir, "lifecycle-binary.flock")
		u, acq, err := TryAcquireSharedLock(l1bPath)
		if err != nil {
			release()
			return nil, err
		}
		if !acq {
			release()
			return nil, port.ErrUninstallInProgress
		}
		unlocks = append(unlocks, u)

		uPub, err := AcquirePublishLock(binDir, 2*time.Second)
		if err != nil {
			release()
			return nil, err
		}
		unlocks = append(unlocks, uPub)
	}

	sharedLockPath, err := pathSharedLockPath(env, goos)
	if err != nil {
		release()
		return nil, err
	}
	uShared, acqShared, err := acquireFlockWithWait(ctx, sharedLockPath, 5*time.Second)
	if err != nil {
		release()
		return nil, err
	}
	if !acqShared {
		release()
		return nil, errors.New("PATH shared resource lock busy")
	}
	unlocks = append(unlocks, uShared)

	var once sync.Once
	return func() {
		once.Do(release)
	}, nil
}

func readManagedPathMetadata(binDir string) (managedPathMetadata, bool, error) {
	metaPath := filepath.Join(binDir, managedPathMetadataFile)
	fi, err := os.Lstat(metaPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return managedPathMetadata{}, false, nil
		}
		return managedPathMetadata{}, false, err
	}
	if fi.Mode()&os.ModeSymlink != 0 || !fi.Mode().IsRegular() {
		return managedPathMetadata{}, false, fmt.Errorf("invalid path metadata file type: %s", metaPath)
	}
	raw, err := os.ReadFile(metaPath)
	if err != nil {
		return managedPathMetadata{}, false, err
	}
	var meta managedPathMetadata
	if err := json.Unmarshal(raw, &meta); err != nil {
		return managedPathMetadata{}, false, err
	}
	if meta.SchemaVersion != 1 || !isHex16(meta.InstallGenID) {
		return managedPathMetadata{}, false, errors.New("corrupt path metadata schema or installGenId")
	}
	if meta.RCFiles == nil {
		meta.RCFiles = []port.FrozenRCEntry{}
	}
	return meta, true, nil
}

func writeManagedPathMetadata(binDir string, meta managedPathMetadata) error {
	if meta.RCFiles == nil {
		meta.RCFiles = []port.FrozenRCEntry{}
	}
	meta.SchemaVersion = 1
	meta.UpdatedAtUnix = time.Now().Unix()
	raw, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	return WriteFilePinned(binDir, managedPathMetadataFile, raw, 0o600)
}

func metadataToFrozenManifest(meta managedPathMetadata) *port.FrozenPathManifest {
	rcs := make([]port.FrozenRCEntry, len(meta.RCFiles))
	copy(rcs, meta.RCFiles)
	var win *port.FrozenWindowsPath
	if meta.WindowsUserPath != nil {
		cp := *meta.WindowsUserPath
		win = &cp
	}
	return &port.FrozenPathManifest{
		InstallGenID:       meta.InstallGenID,
		BinarySHA256:       meta.BinarySHA256,
		BinaryPublishGenID: meta.BinaryPublishGenID,
		GOOS:               meta.GOOS,
		SymlinkPath:        meta.SymlinkPath,
		SymlinkTarget:      meta.SymlinkTarget,
		RCFiles:            rcs,
		WindowsUserPath:    win,
	}
}

// SnapshotManagedPath reads .agent-hud-path-managed.json without modifying disk.
func (m *PathManager) SnapshotManagedPath(env map[string]string) (*port.FrozenPathManifest, bool, error) {
	dd := DataDir(env)
	if dd == "" {
		return nil, false, nil
	}
	binDir := filepath.Join(dd, "bin")
	meta, ok, err := readManagedPathMetadata(binDir)
	if err != nil || !ok {
		return nil, ok, err
	}
	return metadataToFrozenManifest(meta), true, nil
}

func posixManagedBinDir(env map[string]string) string {
	home := HomeDir(env)
	if home == "" {
		return ""
	}
	return filepath.Join(home, ".local", "bin")
}

func dirInPathEnv(env map[string]string, goos, dir string) bool {
	if dir == "" {
		return false
	}
	pathEnv := envVal(env, "PATH")
	if pathEnv == "" && goos == "windows" {
		pathEnv = envVal(env, "Path")
	}
	for _, entry := range splitPathEnv(pathEnv, goos) {
		if entry == "" {
			continue
		}
		if goos == "windows" {
			if normalizeWindowsPathEntry(entry, WinRegExpandSZ, env) == normalizeWindowsPathEntry(dir, WinRegSZ, env) {
				return true
			}
		} else if samePathOrFile(entry, dir) {
			return true
		}
	}
	return false
}

func resolvePOSIXTargetRCFile(env map[string]string, goos, shell string) (rcPath string, dedicated bool) {
	home := HomeDir(env)
	if home == "" {
		return "", false
	}
	switch shell {
	case "zsh":
		base := envVal(env, "ZDOTDIR")
		if base == "" || !strings.HasPrefix(base, "/") || hasControlChars(base) {
			base = home
		}
		return filepath.Join(base, ".zshrc"), false
	case "bash":
		if goos == "darwin" {
			candidates := []string{
				filepath.Join(home, ".bash_profile"),
				filepath.Join(home, ".bash_login"),
				filepath.Join(home, ".profile"),
			}
			for _, cand := range candidates {
				if _, err := os.Lstat(cand); err == nil {
					return cand, false
				}
			}
			return candidates[0], false
		}
		return filepath.Join(home, ".bashrc"), false
	case "fish":
		xdgCfg := envVal(env, "XDG_CONFIG_HOME")
		if xdgCfg == "" || !strings.HasPrefix(xdgCfg, "/") || hasControlChars(xdgCfg) {
			xdgCfg = filepath.Join(home, ".config")
		}
		return filepath.Join(xdgCfg, "fish", "conf.d", "agent-hud.fish"), true
	default:
		return filepath.Join(home, ".profile"), false
	}
}

func shellSingleQuote(p string) string {
	return "'" + strings.ReplaceAll(p, "'", `'\''`) + "'"
}

func fishSingleQuote(p string) string {
	escaped := strings.ReplaceAll(p, `\`, `\\`)
	escaped = strings.ReplaceAll(escaped, `'`, `\'`)
	return "'" + escaped + "'"
}

func formatReloadGuidance(shell, rcPath string) string {
	if rcPath == "" {
		return ""
	}
	switch shell {
	case "fish":
		return fmt.Sprintf("source %s", fishSingleQuote(rcPath))
	case "sh":
		return fmt.Sprintf(". %s", shellSingleQuote(rcPath))
	default:
		return fmt.Sprintf("source %s", shellSingleQuote(rcPath))
	}
}

func buildManagedRCBlockLF(shell string) string {
	if shell == "fish" {
		return strings.Join([]string{
			rcMarkerStart,
			`fish_add_path --prepend "$HOME/.local/bin"`,
			rcMarkerEnd,
		}, "\n")
	}
	return strings.Join([]string{
		rcMarkerStart,
		`case ":$PATH:" in`,
		`  *":$HOME/.local/bin:"*) ;;`,
		`  *) export PATH="$HOME/.local/bin:$PATH" ;;`,
		`esac`,
		rcMarkerEnd,
	}, "\n")
}

type rcParseState int

const (
	rcMarkersNone rcParseState = iota
	rcMarkersValid
	rcMarkersCorrupt
)

type rcMarkerInfo struct {
	state      rcParseState
	startLine  int
	endLine    int
	blockLF    string
	blockSHA   string
	lines      []string
	lineEnding string
	hasTraiNL  bool
}

func parseRCMarkers(raw []byte) rcMarkerInfo {
	lineEnding := "\n"
	if bytes.Contains(raw, []byte("\r\n")) {
		lineEnding = "\r\n"
	}
	text := string(raw)
	hasTraiNL := strings.HasSuffix(text, "\n")
	var lines []string
	if len(text) > 0 {
		trimmed := strings.TrimSuffix(text, "\n")
		trimmed = strings.TrimSuffix(trimmed, "\r")
		if len(text) == 1 && text == "\n" {
			lines = []string{""}
		} else {
			rawLines := strings.Split(trimmed, "\n")
			lines = make([]string, len(rawLines))
			for i, l := range rawLines {
				lines[i] = strings.TrimSuffix(l, "\r")
			}
		}
	}

	startIdx := -1
	endIdx := -1
	pairs := 0
	for i, l := range lines {
		switch l {
		case rcMarkerStart:
			if startIdx != -1 {
				// Nested or duplicate start marker.
				return rcMarkerInfo{state: rcMarkersCorrupt, lines: lines, lineEnding: lineEnding, hasTraiNL: hasTraiNL}
			}
			if pairs > 0 {
				// Second block -> duplicate markers.
				return rcMarkerInfo{state: rcMarkersCorrupt, lines: lines, lineEnding: lineEnding, hasTraiNL: hasTraiNL}
			}
			startIdx = i
		case rcMarkerEnd:
			if startIdx == -1 {
				// Orphan end marker.
				return rcMarkerInfo{state: rcMarkersCorrupt, lines: lines, lineEnding: lineEnding, hasTraiNL: hasTraiNL}
			}
			endIdx = i
			pairs++
			startIdx = -1
		}
	}
	if startIdx != -1 {
		// Unclosed start marker.
		return rcMarkerInfo{state: rcMarkersCorrupt, lines: lines, lineEnding: lineEnding, hasTraiNL: hasTraiNL}
	}
	if pairs == 0 {
		return rcMarkerInfo{state: rcMarkersNone, lines: lines, lineEnding: lineEnding, hasTraiNL: hasTraiNL}
	}

	// Re-find the single valid startIdx since we reset it upon closing.
	for i, l := range lines {
		if l == rcMarkerStart {
			startIdx = i
			break
		}
	}
	blockLF := strings.Join(lines[startIdx:endIdx+1], "\n")
	return rcMarkerInfo{
		state:      rcMarkersValid,
		startLine:  startIdx,
		endLine:    endIdx,
		blockLF:    blockLF,
		blockSHA:   sha256HexBytes([]byte(blockLF)),
		lines:      lines,
		lineEnding: lineEnding,
		hasTraiNL:  hasTraiNL,
	}
}

func isBinaryOrBOM(raw []byte) bool {
	if bytes.HasPrefix(raw, []byte{0xEF, 0xBB, 0xBF}) {
		return true
	}
	return bytes.IndexByte(raw, 0) >= 0
}

type rcCommitResult struct {
	status              string // "created"|"updated"|"up_to_date"|"removed"|"skipped_symlink"|"skipped_foreign"|"skipped_corrupt_marker"|"skipped_concurrent_modification"
	existedBefore       bool
	origBytes           []byte
	origPerm            os.FileMode
	newSHA256           string
	blockSHA256         string
	addedLeadingNewline bool
}

func (m *PathManager) writeRCFileIfUnchanged(
	rcPath string,
	existed bool,
	origInfo os.FileInfo,
	origSHA string,
	newBytes []byte,
) (status string, err error) {
	if hasControlChars(rcPath) {
		return "skipped_foreign", errors.New("rc path contains control characters")
	}
	parentDir := filepath.Dir(rcPath)
	baseName := filepath.Base(rcPath)
	if !existed {
		if err := os.MkdirAll(parentDir, 0o700); err != nil {
			return "", err
		}
	}
	root, err := OpenPinnedRoot(parentDir)
	if err != nil {
		return "", err
	}
	defer func() { _ = root.Close() }()

	if !existed {
		f, oErr := root.OpenFile(baseName, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if oErr != nil {
			if errors.Is(oErr, os.ErrExist) {
				return "skipped_concurrent_modification", nil
			}
			return "", oErr
		}
		cleanup := true
		defer func() {
			if cleanup {
				_ = root.Remove(baseName)
			}
		}()
		if err := f.Chmod(0o600); err != nil {
			_ = f.Close()
			return "", err
		}
		if _, err := f.Write(newBytes); err != nil {
			_ = f.Close()
			return "", err
		}
		if err := f.Sync(); err != nil {
			_ = f.Close()
			return "", err
		}
		if err := f.Close(); err != nil {
			return "", err
		}
		cleanup = false
		return "created", nil
	}

	origPerm := origInfo.Mode().Perm()
	if origPerm == 0 {
		origPerm = 0o600
	}
	tmpName, err := randomTempName(".agent-hud-rc-")
	if err != nil {
		return "", err
	}
	f, err := root.OpenFile(tmpName, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return "", err
	}
	cleanupTmp := true
	defer func() {
		if cleanupTmp {
			_ = root.Remove(tmpName)
		}
	}()
	if err := f.Chmod(origPerm); err != nil {
		_ = f.Close()
		return "", err
	}
	if _, err := f.Write(newBytes); err != nil {
		_ = f.Close()
		return "", err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return "", err
	}
	if err := f.Close(); err != nil {
		return "", err
	}

	if m != nil && m.beforeRCCommitHook != nil {
		m.beforeRCCommitHook(rcPath)
	}

	// Final identity + SHA-256 verification immediately before root.Rename.
	curInfo, lErr := root.Lstat(baseName)
	if lErr != nil || curInfo.Mode()&os.ModeSymlink != 0 || !curInfo.Mode().IsRegular() || !os.SameFile(origInfo, curInfo) {
		return "skipped_concurrent_modification", nil
	}
	curBytes, rErr := root.ReadFile(baseName)
	if rErr != nil || sha256HexBytes(curBytes) != origSHA {
		return "skipped_concurrent_modification", nil
	}

	if err := root.Rename(tmpName, baseName); err != nil {
		return "", err
	}
	cleanupTmp = false
	return "updated", nil
}

func (m *PathManager) removeRCFileIfUnchanged(rcPath string, origInfo os.FileInfo, origSHA string) (string, error) {
	parentDir := filepath.Dir(rcPath)
	baseName := filepath.Base(rcPath)
	root, err := OpenPinnedRoot(parentDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "removed", nil
		}
		return "", err
	}
	defer func() { _ = root.Close() }()

	if m != nil && m.beforeRCCommitHook != nil {
		m.beforeRCCommitHook(rcPath)
	}

	curInfo, lErr := root.Lstat(baseName)
	if lErr != nil {
		if errors.Is(lErr, os.ErrNotExist) {
			return "removed", nil
		}
		return "", lErr
	}
	if curInfo.Mode()&os.ModeSymlink != 0 || !curInfo.Mode().IsRegular() || !os.SameFile(origInfo, curInfo) {
		return "skipped_concurrent_modification", nil
	}
	curBytes, rErr := root.ReadFile(baseName)
	if rErr != nil || sha256HexBytes(curBytes) != origSHA {
		return "skipped_concurrent_modification", nil
	}
	if err := root.Remove(baseName); err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	return "removed", nil
}

func (m *PathManager) installPOSIXRCBlock(rcPath, shell string, dedicated bool, prevEntry *port.FrozenRCEntry) (rcCommitResult, error) {
	if hasControlChars(rcPath) {
		return rcCommitResult{status: "skipped_foreign"}, errors.New("rc path contains control characters")
	}
	desiredBlockLF := buildManagedRCBlockLF(shell)
	desiredBlockSHA := sha256HexBytes([]byte(desiredBlockLF))

	fi, lErr := os.Lstat(rcPath)
	if lErr != nil && !errors.Is(lErr, os.ErrNotExist) {
		return rcCommitResult{}, lErr
	}
	existed := lErr == nil
	if existed {
		if fi.Mode()&os.ModeSymlink != 0 {
			return rcCommitResult{status: "skipped_symlink"}, nil
		}
		if !fi.Mode().IsRegular() {
			return rcCommitResult{status: "skipped_foreign"}, nil
		}
		origBytes, err := os.ReadFile(rcPath)
		if err != nil {
			return rcCommitResult{}, err
		}
		if isBinaryOrBOM(origBytes) {
			return rcCommitResult{status: "skipped_foreign"}, nil
		}
		origSHA := sha256HexBytes(origBytes)
		parsed := parseRCMarkers(origBytes)
		switch parsed.state {
		case rcMarkersCorrupt:
			return rcCommitResult{status: "skipped_corrupt_marker"}, nil
		case rcMarkersNone:
			if dedicated {
				return rcCommitResult{status: "skipped_foreign"}, nil
			}
			le := parsed.lineEnding
			blockRendered := strings.ReplaceAll(desiredBlockLF, "\n", le)
			var buf bytes.Buffer
			buf.Write(origBytes)
			addedLeadingNL := false
			if len(origBytes) > 0 && origBytes[len(origBytes)-1] != '\n' {
				buf.WriteString(le)
				addedLeadingNL = true
			}
			buf.WriteString(blockRendered)
			buf.WriteString(le)
			newBytes := buf.Bytes()
			status, wErr := m.writeRCFileIfUnchanged(rcPath, true, fi, origSHA, newBytes)
			if wErr != nil {
				return rcCommitResult{}, wErr
			}
			return rcCommitResult{
				status:              status,
				existedBefore:       true,
				origBytes:           origBytes,
				origPerm:            fi.Mode().Perm(),
				newSHA256:           sha256HexBytes(newBytes),
				blockSHA256:         desiredBlockSHA,
				addedLeadingNewline: addedLeadingNL,
			}, nil
		case rcMarkersValid:
			if parsed.blockLF == desiredBlockLF {
				addedNL := false
				if prevEntry != nil {
					addedNL = prevEntry.AddedLeadingNewline
				}
				return rcCommitResult{
					status:              "up_to_date",
					existedBefore:       true,
					blockSHA256:         parsed.blockSHA,
					addedLeadingNewline: addedNL,
				}, nil
			}
			// Existing managed block differs from current template: only replace if it matches prior recorded blockSha256.
			if prevEntry == nil || prevEntry.BlockSHA256 != parsed.blockSHA {
				return rcCommitResult{status: "skipped_foreign"}, nil
			}
			newLines := make([]string, 0, len(parsed.lines))
			newLines = append(newLines, parsed.lines[:parsed.startLine]...)
			newLines = append(newLines, strings.Split(desiredBlockLF, "\n")...)
			newLines = append(newLines, parsed.lines[parsed.endLine+1:]...)
			newText := strings.Join(newLines, parsed.lineEnding) + parsed.lineEnding
			newBytes := []byte(newText)
			status, wErr := m.writeRCFileIfUnchanged(rcPath, true, fi, origSHA, newBytes)
			if wErr != nil {
				return rcCommitResult{}, wErr
			}
			return rcCommitResult{
				status:              status,
				existedBefore:       true,
				origBytes:           origBytes,
				origPerm:            fi.Mode().Perm(),
				newSHA256:           sha256HexBytes(newBytes),
				blockSHA256:         desiredBlockSHA,
				addedLeadingNewline: prevEntry.AddedLeadingNewline,
			}, nil
		}
	}

	// File does not exist: create with O_CREATE|O_EXCL 0600.
	newBytes := []byte(desiredBlockLF + "\n")
	status, wErr := m.writeRCFileIfUnchanged(rcPath, false, nil, "", newBytes)
	if wErr != nil {
		return rcCommitResult{}, wErr
	}
	return rcCommitResult{
		status:              status,
		existedBefore:       false,
		newSHA256:           sha256HexBytes(newBytes),
		blockSHA256:         desiredBlockSHA,
		addedLeadingNewline: false,
	}, nil
}

func (m *PathManager) uninstallPOSIXRCEntry(entry port.FrozenRCEntry) (status string, err error) {
	fi, lErr := os.Lstat(entry.Path)
	if lErr != nil {
		if errors.Is(lErr, os.ErrNotExist) {
			return "already_absent", nil
		}
		return "", lErr
	}
	if fi.Mode()&os.ModeSymlink != 0 {
		return "skipped_symlink", nil
	}
	if !fi.Mode().IsRegular() {
		return "skipped_foreign", nil
	}
	origBytes, err := os.ReadFile(entry.Path)
	if err != nil {
		return "", err
	}
	if isBinaryOrBOM(origBytes) {
		return "skipped_foreign", nil
	}
	origSHA := sha256HexBytes(origBytes)
	parsed := parseRCMarkers(origBytes)
	switch parsed.state {
	case rcMarkersCorrupt:
		return "skipped_corrupt_marker", nil
	case rcMarkersNone:
		return "already_absent", nil
	case rcMarkersValid:
		if entry.BlockSHA256 != "" && parsed.blockSHA != entry.BlockSHA256 {
			return "skipped_foreign", nil
		}
		remaining := make([]string, 0, len(parsed.lines))
		remaining = append(remaining, parsed.lines[:parsed.startLine]...)
		remaining = append(remaining, parsed.lines[parsed.endLine+1:]...)

		var newText string
		if len(remaining) > 0 {
			newText = strings.Join(remaining, parsed.lineEnding)
			if !entry.AddedLeadingNewline || parsed.endLine < len(parsed.lines)-1 {
				newText += parsed.lineEnding
			}
		}
		if entry.DedicatedFile && strings.TrimSpace(newText) == "" {
			return m.removeRCFileIfUnchanged(entry.Path, fi, origSHA)
		}
		st, wErr := m.writeRCFileIfUnchanged(entry.Path, true, fi, origSHA, []byte(newText))
		if wErr != nil {
			return "", wErr
		}
		if st == "updated" {
			return "removed", nil
		}
		return st, nil
	}
	return "already_absent", nil
}

func (m *PathManager) rollbackRCWrite(rcPath string, rec rcCommitResult) error {
	if rec.status != "created" && rec.status != "updated" {
		return nil
	}
	fi, lErr := os.Lstat(rcPath)
	if lErr != nil {
		if errors.Is(lErr, os.ErrNotExist) && !rec.existedBefore {
			return nil
		}
		return lErr
	}
	if fi.Mode()&os.ModeSymlink != 0 || !fi.Mode().IsRegular() {
		return errors.New("rc file type drifted before rollback")
	}
	if !rec.existedBefore {
		st, err := m.removeRCFileIfUnchanged(rcPath, fi, rec.newSHA256)
		if err != nil {
			return err
		}
		if st != "removed" {
			return fmt.Errorf("rc rollback skipped: %s", st)
		}
		return nil
	}
	st, err := m.writeRCFileIfUnchanged(rcPath, true, fi, rec.newSHA256, rec.origBytes)
	if err != nil {
		return err
	}
	if st != "updated" {
		return fmt.Errorf("rc rollback skipped: %s", st)
	}
	return nil
}

func expandWindowsPercentVars(raw string, env map[string]string) string {
	var b strings.Builder
	for i := 0; i < len(raw); {
		if raw[i] == '%' {
			end := strings.IndexByte(raw[i+1:], '%')
			if end > 0 {
				varName := raw[i+1 : i+1+end]
				if val, ok := lookupEnvCaseInsensitive(env, varName); ok {
					b.WriteString(val)
					i += end + 2
					continue
				}
			}
		}
		b.WriteByte(raw[i])
		i++
	}
	return b.String()
}

func lookupEnvCaseInsensitive(env map[string]string, key string) (string, bool) {
	if env != nil {
		if v, ok := env[key]; ok {
			return v, true
		}
		for k, v := range env {
			if strings.EqualFold(k, key) {
				return v, true
			}
		}
		return "", false
	}
	return os.LookupEnv(key)
}

func normalizeWindowsPathEntry(entry string, valType uint32, env map[string]string) string {
	s := strings.TrimSpace(entry)
	if valType == WinRegExpandSZ {
		s = expandWindowsPercentVars(s, env)
	}
	s = strings.ReplaceAll(s, "/", `\`)
	for len(s) > 3 && strings.HasSuffix(s, `\`) {
		s = strings.TrimSuffix(s, `\`)
	}
	// Preserve drive root "c:\" while trimming trailing slash on non-drive paths.
	if len(s) > 1 && strings.HasSuffix(s, `\`) && (len(s) != 3 || s[1] != ':') {
		s = strings.TrimRight(s, `\`)
	}
	return strings.ToLower(s)
}

func splitWindowsPathEntries(raw string) []string {
	if raw == "" {
		return nil
	}
	parts := strings.Split(raw, ";")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

// InspectPath returns pure read-only PATH integration status with zero locks and zero writes.
func (m *PathManager) InspectPath(env map[string]string) port.PathConfigReport {
	goos := m.effectiveGOOS()
	shell := detectPathShell(env, goos)
	dd, ddErr := ValidateDataDirEnv(env)
	stablePath := ""
	if ddErr == nil && dd != "" {
		stablePath = filepath.Join(dd, "bin", binaryNameForOS(goos))
	}
	rep := newBasePathReport("status", goos, shell, stablePath)
	rep.OK = true

	if ddErr != nil || dd == "" {
		rep.Action = "missing"
		rep.Reason = "invalid_data_dir"
		return rep
	}

	binDir := filepath.Join(dd, "bin")
	meta, hasMeta, metaErr := readManagedPathMetadata(binDir)
	if metaErr != nil {
		rep.MetadataWarning = fmt.Sprintf("corrupt_metadata: %v", metaErr)
	}
	stableExists := isExecutableRegularFile(stablePath, goos)

	if goos == "windows" {
		rep.SymlinkAction = "not_applicable"
		rep.WindowsUserPath = binDir
		var inUserReg bool
		st, stErr := m.resolveWinStore()
		if stErr != nil {
			if m != nil && m.disallowRealWinReg {
				rep.OK = false
				rep.Action = "failed"
				rep.Reason = "registry_guard"
				rep.Error = stErr.Error()
				return rep
			}
		} else if st != nil {
			if rawVal, valType, exists, rErr := st.ReadUserPath(); rErr == nil && exists {
				wantNorm := normalizeWindowsPathEntry(binDir, WinRegSZ, env)
				for _, e := range splitWindowsPathEntries(rawVal) {
					if normalizeWindowsPathEntry(e, valType, env) == wantNorm {
						inUserReg = true
						break
					}
				}
			}
		}
		inProcPath := dirInPathEnv(env, goos, binDir)
		if inUserReg {
			if inProcPath {
				rep.Action = "configured"
				rep.WindowsPathAction = "configured"
				rep.ReloadRequired = false
			} else {
				rep.Action = "configured"
				rep.WindowsPathAction = "configured"
				rep.ReloadRequired = true
				rep.PathGuidance = fmt.Sprintf(`Open a new terminal or run: $env:Path = "%s;$env:Path"`, binDir)
			}
		} else if inProcPath {
			rep.Action = "already_in_path"
			rep.WindowsPathAction = "already_in_path"
			rep.ReloadRequired = false
		} else {
			rep.Action = "missing"
			rep.WindowsPathAction = "missing"
			rep.ReloadRequired = true
			if !stableExists {
				rep.Reason = "stable_binary_missing"
			}
			rep.PathGuidance = fmt.Sprintf(`$env:Path = "%s;$env:Path"`, binDir)
		}
		return rep
	}

	// POSIX inspection.
	managedBinDir := posixManagedBinDir(env)
	symlinkPath := ""
	if managedBinDir != "" {
		symlinkPath = filepath.Join(managedBinDir, "agent-hud")
	}
	rep.SymlinkPath = symlinkPath
	rep.SymlinkAction = inspectPOSIXSymlinkStatus(symlinkPath, stablePath)

	managedDirInPath := dirInPathEnv(env, goos, managedBinDir)
	rcPath, dedicated := resolvePOSIXTargetRCFile(env, goos, shell)

	rcFileSet := make(map[string]struct{})
	if hasMeta {
		for _, rce := range meta.RCFiles {
			if rce.Path != "" {
				rcFileSet[rce.Path] = struct{}{}
				rep.RCFiles = append(rep.RCFiles, rce.Path)
			}
		}
	}

	if managedDirInPath {
		rep.RCAction = "already_in_path"
		rep.ReloadRequired = false
	} else {
		rep.RCAction = inspectPOSIXRCStatus(rcPath, dedicated)
		rep.ReloadRequired = true
		if rep.RCAction == "configured" {
			if _, ok := rcFileSet[rcPath]; !ok && rcPath != "" {
				rep.RCFiles = append(rep.RCFiles, rcPath)
			}
			rep.PathGuidance = formatReloadGuidance(shell, rcPath)
		} else if managedBinDir != "" {
			_, rep.PathGuidance = detectShellAndGuidance(env, goos, managedBinDir, false, false)
		}
	}

	if rep.SymlinkAction == "ok" && rep.RCAction == "already_in_path" {
		rep.Action = "already_in_path"
	} else if rep.SymlinkAction == "ok" && rep.RCAction == "configured" {
		rep.Action = "configured"
	} else {
		rep.Action = "missing"
	}
	return rep
}

func inspectPOSIXSymlinkStatus(symlinkPath, stablePath string) string {
	if symlinkPath == "" {
		return "missing"
	}
	fi, err := os.Lstat(symlinkPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "missing"
		}
		return "foreign"
	}
	if fi.Mode()&os.ModeSymlink == 0 {
		return "foreign"
	}
	if _, sErr := os.Stat(symlinkPath); sErr != nil {
		if errors.Is(sErr, os.ErrNotExist) {
			return "broken"
		}
		return "foreign"
	}
	if stablePath != "" && samePathOrFile(symlinkPath, stablePath) {
		return "ok"
	}
	return "foreign"
}

func inspectPOSIXRCStatus(rcPath string, dedicated bool) string {
	if rcPath == "" {
		return "missing"
	}
	fi, err := os.Lstat(rcPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "missing"
		}
		return "skipped_foreign"
	}
	if fi.Mode()&os.ModeSymlink != 0 {
		return "skipped_symlink"
	}
	if !fi.Mode().IsRegular() {
		return "skipped_foreign"
	}
	raw, err := os.ReadFile(rcPath)
	if err != nil {
		return "skipped_foreign"
	}
	if isBinaryOrBOM(raw) {
		return "skipped_foreign"
	}
	parsed := parseRCMarkers(raw)
	switch parsed.state {
	case rcMarkersValid:
		return "configured"
	case rcMarkersCorrupt:
		return "skipped_corrupt_marker"
	default:
		if dedicated {
			return "skipped_foreign"
		}
		return "missing"
	}
}

func (m *PathManager) computeNextInstallGenID(prev managedPathMetadata, hasPrev bool, stableSHA, livePublishGenID string) (string, error) {
	if hasPrev && isHex16(prev.InstallGenID) && prev.BinarySHA256 == stableSHA && prev.BinaryPublishGenID == livePublishGenID {
		return prev.InstallGenID, nil
	}
	return randomHex16(prev.InstallGenID)
}

func readLiveBinaryPublishGenID(binDir, binName, expectedSHA string) string {
	meta, ok := readManagedMetadata(filepath.Join(binDir, managedBinaryMetadataFile))
	if !ok || meta.BinaryName != binName || meta.SHA256 != expectedSHA {
		return ""
	}
	if isHex16(meta.PublishGenID) {
		return meta.PublishGenID
	}
	return ""
}

// InstallPath idempotently integrates agent-hud into the user's PATH on Linux, macOS, or Windows.
func (m *PathManager) InstallPath(ctx context.Context, env map[string]string, opts port.PathInstallOptions) (port.PathConfigReport, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	goos := m.effectiveGOOS()
	shell := detectPathShell(env, goos)
	dd, ddErr := ValidateDataDirEnv(env)
	stablePath := ""
	if ddErr == nil && dd != "" {
		stablePath = filepath.Join(dd, "bin", binaryNameForOS(goos))
	}
	rep := newBasePathReport("install", goos, shell, stablePath)

	if err := ctx.Err(); err != nil {
		rep.Action = "failed"
		rep.Reason = "canceled"
		rep.Error = err.Error()
		return rep, err
	}

	if opts.NoModifyPath || isNoModifyPathEnv(env) {
		rep.OK = true
		rep.Action = "skipped"
		rep.Reason = "opt_out"
		if stablePath != "" {
			_, rep.PathGuidance = detectShellAndGuidance(env, goos, filepath.Dir(stablePath), false, false)
		}
		return rep, nil
	}

	if ddErr != nil || dd == "" {
		rep.Action = "failed"
		rep.Reason = "invalid_data_dir"
		rep.Error = ddErr.Error()
		return rep, ddErr
	}
	if IsRepoOverlapDir(dd) {
		err := fmt.Errorf("refusing to configure PATH for repository checkout directory %s", dd)
		rep.Action = "failed"
		rep.Reason = "repo_overlap"
		rep.Error = err.Error()
		return rep, err
	}
	if !isExecutableRegularFile(stablePath, goos) {
		err := fmt.Errorf("stable binary missing at %s", stablePath)
		rep.Action = "failed"
		rep.Reason = "stable_binary_missing"
		rep.Error = err.Error()
		return rep, err
	}

	binDir := filepath.Dir(stablePath)
	if goos == "windows" {
		return m.installWindowsPath(ctx, env, goos, dd, binDir, stablePath, rep)
	}
	return m.installPOSIXPath(ctx, env, goos, shell, dd, binDir, stablePath, rep)
}

func (m *PathManager) installWindowsPath(
	ctx context.Context,
	env map[string]string,
	goos, dd, binDir, stablePath string,
	rep port.PathConfigReport,
) (port.PathConfigReport, error) {
	rep.SymlinkAction = "not_applicable"
	rep.WindowsUserPath = binDir

	if strings.Contains(binDir, ";") || hasControlChars(binDir) {
		err := errors.New("windows PATH entry cannot contain ';' or control characters")
		rep.Action = "failed"
		rep.Reason = "invalid_path_entry"
		rep.Error = err.Error()
		return rep, err
	}

	winStore, err := m.resolveWinStore()
	if err != nil {
		rep.Action = "failed"
		rep.Reason = "registry_unavailable"
		rep.Error = err.Error()
		return rep, err
	}

	unlock, err := acquirePathLocks(ctx, env, goos, dd, binDir, true)
	if err != nil {
		rep.Action = "failed"
		if errors.Is(err, port.ErrUninstallInProgress) {
			rep.Reason = "uninstall_in_progress"
		} else {
			rep.Reason = "lock_error"
		}
		rep.Error = err.Error()
		return rep, err
	}
	locksReleased := false
	releaseLocks := func() {
		if !locksReleased {
			locksReleased = true
			unlock()
		}
	}
	defer releaseLocks()

	// Re-verify stable binary inside locks.
	if !isExecutableRegularFile(stablePath, goos) {
		err := fmt.Errorf("stable binary missing at %s", stablePath)
		rep.Action = "failed"
		rep.Reason = "stable_binary_missing"
		rep.Error = err.Error()
		return rep, err
	}

	stableSHA, _, err := fileSHA256(stablePath)
	if err != nil {
		rep.Action = "failed"
		rep.Reason = "read_binary_failed"
		rep.Error = err.Error()
		return rep, err
	}
	livePubGen := readLiveBinaryPublishGenID(binDir, binaryNameForOS(goos), stableSHA)
	prevMeta, hasPrev, _ := readManagedPathMetadata(binDir)
	genID, err := m.computeNextInstallGenID(prevMeta, hasPrev, stableSHA, livePubGen)
	if err != nil {
		rep.Action = "failed"
		rep.Reason = "gen_id_failed"
		rep.Error = err.Error()
		return rep, err
	}

	origVal, origType, origExists, err := winStore.ReadUserPath()
	if err != nil {
		rep.Action = "failed"
		rep.Reason = "registry_read_failed"
		rep.Error = err.Error()
		return rep, err
	}

	writeType := origType
	if !origExists || writeType == 0 {
		writeType = WinRegExpandSZ
	}
	wantNorm := normalizeWindowsPathEntry(binDir, WinRegSZ, env)
	alreadyPresent := false
	for _, entry := range splitWindowsPathEntries(origVal) {
		if normalizeWindowsPathEntry(entry, writeType, env) == wantNorm {
			alreadyPresent = true
			break
		}
	}

	if hasPrev && prevMeta.WindowsUserPath != nil && strings.TrimSpace(prevMeta.WindowsUserPath.Entry) != "" {
		prevNorm := normalizeWindowsPathEntry(prevMeta.WindowsUserPath.Entry, WinRegSZ, env)
		if prevNorm != "" && prevNorm != wantNorm {
			rep.ManualFollowups = append(rep.ManualFollowups,
				fmt.Sprintf("Previous managed Windows PATH entry (%s) drifted from current %s; review user PATH manually if the old entry is no longer needed", prevMeta.WindowsUserPath.Entry, binDir))
		}
	}

	var (
		addedByAgentHUD bool
		modifiedReg     bool
		newVal          string
	)
	if alreadyPresent {
		if hasPrev && prevMeta.WindowsUserPath != nil &&
			normalizeWindowsPathEntry(prevMeta.WindowsUserPath.Entry, WinRegSZ, env) == wantNorm {
			addedByAgentHUD = prevMeta.WindowsUserPath.AddedByAgentHUD
		} else {
			addedByAgentHUD = false
		}
		if addedByAgentHUD {
			rep.WindowsPathAction = "up_to_date"
		} else {
			rep.WindowsPathAction = "already_in_path"
		}
	} else {
		if origVal == "" {
			newVal = binDir
		} else if strings.HasSuffix(origVal, ";") {
			newVal = origVal + binDir
		} else {
			newVal = origVal + ";" + binDir
		}
		if err := winStore.WriteUserPath(newVal, writeType); err != nil {
			rep.Action = "failed"
			rep.Reason = "registry_write_failed"
			rep.Error = err.Error()
			return rep, err
		}
		// Write-then-readback verification.
		rbVal, rbType, rbExists, rbErr := winStore.ReadUserPath()
		if rbErr != nil || !rbExists || rbVal != newVal || rbType != writeType {
			err := errors.New("windows registry PATH write readback verification failed")
			rep.Action = "failed"
			rep.Reason = "registry_verify_failed"
			rep.Error = err.Error()
			return rep, err
		}
		addedByAgentHUD = true
		modifiedReg = true
		rep.WindowsPathAction = "added"
	}

	newMeta := managedPathMetadata{
		SchemaVersion:      1,
		InstallGenID:       genID,
		BinarySHA256:       stableSHA,
		BinaryPublishGenID: livePubGen,
		GOOS:               goos,
		RCFiles:            []port.FrozenRCEntry{},
		WindowsUserPath: &port.FrozenWindowsPath{
			Entry:           binDir,
			AddedByAgentHUD: addedByAgentHUD,
		},
	}

	metaErr := func() error {
		if m.beforeMetaWriteHook != nil {
			if err := m.beforeMetaWriteHook(); err != nil {
				return err
			}
		}
		return writeManagedPathMetadata(binDir, newMeta)
	}()
	if metaErr != nil {
		if modifiedReg {
			curVal, curType, _, rErr := winStore.ReadUserPath()
			if rErr != nil || curVal != newVal || curType != writeType || winStore.WriteUserPath(origVal, writeType) != nil {
				rep.Action = "partial_failure"
				rep.Reason = "rollback_incomplete"
				rep.Error = metaErr.Error()
				rep.PreservedPaths = append(rep.PreservedPaths, binDir)
				rep.ManualFollowups = append(rep.ManualFollowups, fmt.Sprintf("Remove %s from HKCU\\Environment\\Path manually if desired", binDir))
				return rep, metaErr
			}
		}
		rep.Action = "failed"
		rep.Reason = "write_metadata_failed"
		rep.Error = metaErr.Error()
		return rep, metaErr
	}

	// Release ALL locks strictly BEFORE broadcasting WM_SETTINGCHANGE!
	releaseLocks()

	if modifiedReg {
		sent, _ := winStore.BroadcastEnvChange(ctx)
		rep.BroadcastSent = sent
	}

	inProcPath := dirInPathEnv(env, goos, binDir)
	rep.ReloadRequired = !inProcPath
	if rep.ReloadRequired {
		rep.PathGuidance = fmt.Sprintf(`Open a new terminal or run: $env:Path = "%s;$env:Path"`, binDir)
	}
	rep.OK = true
	if modifiedReg {
		rep.Action = "installed"
	} else if !hasPrev {
		rep.Action = "already_in_path"
	} else {
		rep.Action = "up_to_date"
	}
	return rep, nil
}

func (m *PathManager) installPOSIXPath(
	ctx context.Context,
	env map[string]string,
	goos, shell, dd, binDir, stablePath string,
	rep port.PathConfigReport,
) (port.PathConfigReport, error) {
	home := HomeDir(env)
	if home == "" || hasControlChars(home) || !strings.HasPrefix(home, "/") {
		err := errors.New("HOME directory is empty or not an absolute POSIX path")
		rep.Action = "failed"
		rep.Reason = "invalid_home"
		rep.Error = err.Error()
		return rep, err
	}
	managedBinDir := filepath.Join(home, ".local", "bin")
	if samePathOrFile(managedBinDir, binDir) {
		err := errors.New("managed symlink directory overlaps stable binary directory")
		rep.Action = "failed"
		rep.Reason = "invalid_data_dir"
		rep.Error = err.Error()
		return rep, err
	}
	symlinkPath := filepath.Join(managedBinDir, "agent-hud")
	rep.SymlinkPath = symlinkPath

	unlock, err := acquirePathLocks(ctx, env, goos, dd, binDir, true)
	if err != nil {
		rep.Action = "failed"
		if errors.Is(err, port.ErrUninstallInProgress) {
			rep.Reason = "uninstall_in_progress"
		} else {
			rep.Reason = "lock_error"
		}
		rep.Error = err.Error()
		return rep, err
	}
	defer unlock()

	// Re-verify stable binary inside locks before touching symlink or rc.
	if !isExecutableRegularFile(stablePath, goos) {
		err := fmt.Errorf("stable binary missing at %s", stablePath)
		rep.Action = "failed"
		rep.Reason = "stable_binary_missing"
		rep.Error = err.Error()
		return rep, err
	}

	stableSHA, _, err := fileSHA256(stablePath)
	if err != nil {
		rep.Action = "failed"
		rep.Reason = "read_binary_failed"
		rep.Error = err.Error()
		return rep, err
	}
	livePubGen := readLiveBinaryPublishGenID(binDir, binaryNameForOS(goos), stableSHA)
	prevMeta, hasPrev, _ := readManagedPathMetadata(binDir)
	genID, err := m.computeNextInstallGenID(prevMeta, hasPrev, stableSHA, livePubGen)
	if err != nil {
		rep.Action = "failed"
		rep.Reason = "gen_id_failed"
		rep.Error = err.Error()
		return rep, err
	}

	if err := os.MkdirAll(managedBinDir, 0o750); err != nil {
		rep.Action = "failed"
		rep.Reason = "mkdir_failed"
		rep.Error = err.Error()
		return rep, err
	}

	symlinkAction, createdNewLink, repairedOldTarget, linkErr := m.ensurePOSIXSymlink(symlinkPath, stablePath, prevMeta, hasPrev)
	if linkErr != nil {
		rep.Action = "failed"
		rep.Reason = "symlink_failed"
		rep.Error = linkErr.Error()
		return rep, linkErr
	}
	rep.SymlinkAction = symlinkAction

	if symlinkAction == "skipped_foreign" {
		rep.OK = true
		rep.Action = "skipped"
		rep.Reason = "skipped_foreign"
		rep.PreservedPaths = append(rep.PreservedPaths, symlinkPath)
		rep.ManualFollowups = append(rep.ManualFollowups, fmt.Sprintf("Existing non-managed entry at %s was preserved; add %s to PATH manually if desired", symlinkPath, binDir))
		_, rep.PathGuidance = detectShellAndGuidance(env, goos, binDir, false, false)
		return rep, nil
	}

	managedDirInPath := dirInPathEnv(env, goos, managedBinDir)
	mergedRCs := make([]port.FrozenRCEntry, len(prevMeta.RCFiles))
	copy(mergedRCs, prevMeta.RCFiles)

	var (
		rcResult     rcCommitResult
		targetRCPath string
		rcChanged    bool
	)
	if managedDirInPath {
		rep.RCAction = "already_in_path"
		rep.ReloadRequired = false
	} else {
		var dedicated bool
		targetRCPath, dedicated = resolvePOSIXTargetRCFile(env, goos, shell)
		var prevEntry *port.FrozenRCEntry
		for i := range mergedRCs {
			if canonicalPathKey(mergedRCs[i].Path) == canonicalPathKey(targetRCPath) {
				cp := mergedRCs[i]
				prevEntry = &cp
				break
			}
		}
		rcRes, rcErr := m.installPOSIXRCBlock(targetRCPath, shell, dedicated, prevEntry)
		if rcErr != nil {
			// Roll back symlink if we just created it.
			m.rollbackSymlinkBestEffort(symlinkPath, stablePath, createdNewLink, repairedOldTarget)
			rep.Action = "failed"
			rep.Reason = "rc_write_failed"
			rep.Error = rcErr.Error()
			return rep, rcErr
		}
		rcResult = rcRes
		rep.RCAction = rcRes.status
		rep.ReloadRequired = true

		switch rcRes.status {
		case "created", "updated", "up_to_date":
			rcChanged = rcRes.status == "created" || rcRes.status == "updated"
			newEntry := port.FrozenRCEntry{
				Path:                targetRCPath,
				Shell:               shell,
				DirEntry:            managedBinDir,
				DedicatedFile:       dedicated,
				BlockSHA256:         rcRes.blockSHA256,
				AddedLeadingNewline: rcRes.addedLeadingNewline,
			}
			mergedRCs = upsertRCEntry(mergedRCs, newEntry)
			rep.PathGuidance = formatReloadGuidance(shell, targetRCPath)
		default:
			// skipped_symlink | skipped_foreign | skipped_corrupt_marker | skipped_concurrent_modification
			rep.PreservedPaths = append(rep.PreservedPaths, targetRCPath)
			_, rep.PathGuidance = detectShellAndGuidance(env, goos, managedBinDir, false, false)
			rep.ManualFollowups = append(rep.ManualFollowups, fmt.Sprintf("Skipped modifying %s (%s); add %s to PATH manually", targetRCPath, rcRes.status, managedBinDir))
		}
	}

	for _, e := range mergedRCs {
		rep.RCFiles = append(rep.RCFiles, e.Path)
	}

	// Only persist/update metadata when symlink is owned/installed.
	newMeta := managedPathMetadata{
		SchemaVersion:      1,
		InstallGenID:       genID,
		BinarySHA256:       stableSHA,
		BinaryPublishGenID: livePubGen,
		GOOS:               goos,
		SymlinkPath:        symlinkPath,
		SymlinkTarget:      stablePath,
		RCFiles:            mergedRCs,
	}

	metaErr := func() error {
		if m.beforeMetaWriteHook != nil {
			if err := m.beforeMetaWriteHook(); err != nil {
				return err
			}
		}
		return writeManagedPathMetadata(binDir, newMeta)
	}()
	if metaErr != nil {
		var rollbackFailures []string
		if rcChanged {
			if rbErr := m.rollbackRCWrite(targetRCPath, rcResult); rbErr != nil {
				rollbackFailures = append(rollbackFailures, targetRCPath)
			}
		}
		if createdNewLink || repairedOldTarget != "" {
			if rbErr := m.rollbackSymlinkChecked(symlinkPath, stablePath, createdNewLink, repairedOldTarget); rbErr != nil {
				rollbackFailures = append(rollbackFailures, symlinkPath)
			}
		}
		if len(rollbackFailures) > 0 {
			rep.Action = "partial_failure"
			rep.Reason = "rollback_incomplete"
			rep.Error = metaErr.Error()
			rep.PreservedPaths = append(rep.PreservedPaths, rollbackFailures...)
			return rep, metaErr
		}
		rep.Action = "failed"
		rep.Reason = "write_metadata_failed"
		rep.Error = metaErr.Error()
		return rep, metaErr
	}

	rep.OK = true
	switch rep.RCAction {
	case "skipped_symlink", "skipped_foreign", "skipped_corrupt_marker", "skipped_concurrent_modification":
		rep.Action = "skipped"
		rep.Reason = rep.RCAction
		return rep, nil
	}

	if symlinkAction == "created" || symlinkAction == "repaired" || rcChanged {
		rep.Action = "installed"
	} else if rep.RCAction == "already_in_path" && !hasPrev {
		rep.Action = "already_in_path"
	} else {
		rep.Action = "up_to_date"
	}
	return rep, nil
}

func (m *PathManager) ensurePOSIXSymlink(symlinkPath, stablePath string, prevMeta managedPathMetadata, hasPrev bool) (action string, createdNew bool, repairedOldTarget string, err error) {
	fi, lErr := os.Lstat(symlinkPath)
	if errors.Is(lErr, os.ErrNotExist) {
		if sErr := os.Symlink(stablePath, symlinkPath); sErr == nil {
			return "created", true, "", nil
		} else if !errors.Is(sErr, os.ErrExist) {
			return "", false, "", sErr
		}
		// Concurrent EEXIST: fall through to strict four-state inspection.
		fi, lErr = os.Lstat(symlinkPath)
		if lErr != nil {
			return "", false, "", lErr
		}
	} else if lErr != nil {
		return "", false, "", lErr
	}

	// State 1: non-symlink (regular file, directory, etc.) -> skipped_foreign.
	if fi.Mode()&os.ModeSymlink == 0 {
		return "skipped_foreign", false, "", nil
	}

	// State 2: symlink whose target resolves cleanly.
	if _, sErr := os.Stat(symlinkPath); sErr == nil {
		if samePathOrFile(symlinkPath, stablePath) {
			return "up_to_date", false, "", nil
		}
		if rawT, rErr := os.Readlink(symlinkPath); rErr == nil && rawT == stablePath {
			return "up_to_date", false, "", nil
		}
		return "skipped_foreign", false, "", nil
	} else if !errors.Is(sErr, os.ErrNotExist) {
		// State 4: non-ENOENT error (e.g., ELOOP/permission) -> conservative skipped_foreign.
		return "skipped_foreign", false, "", nil
	}

	// State 3: dangling symlink (os.Stat returned ENOENT while stablePath exists).
	// Require explicit managed metadata ownership: valid metadata, matching symlinkPath,
	// AND exact raw Readlink == prevMeta.SymlinkTarget (NEVER lexical equivalence!).
	if !hasPrev || prevMeta.SymlinkPath == "" || prevMeta.SymlinkTarget == "" {
		return "skipped_foreign", false, "", nil
	}
	if canonicalPathKey(prevMeta.SymlinkPath) != canonicalPathKey(symlinkPath) {
		return "skipped_foreign", false, "", nil
	}
	rawTarget, rErr := os.Readlink(symlinkPath)
	if rErr != nil || rawTarget != prevMeta.SymlinkTarget {
		return "skipped_foreign", false, "", nil
	}

	linkDir := filepath.Dir(symlinkPath)
	linkBase := filepath.Base(symlinkPath)
	root, err := OpenPinnedRoot(linkDir)
	if err != nil {
		return "", false, "", err
	}
	defer func() { _ = root.Close() }()

	if m != nil && m.beforeSymlinkRemoveHook != nil {
		m.beforeSymlinkRemoveHook(symlinkPath)
	}

	// Final verification immediately before root.Remove: Lstat + ModeSymlink + SameFile + Readlink.
	curFi, cErr := root.Lstat(linkBase)
	if cErr != nil || curFi.Mode()&os.ModeSymlink == 0 || !os.SameFile(fi, curFi) {
		return "skipped_foreign", false, "", nil
	}
	curTarget, rErr := os.Readlink(symlinkPath)
	if rErr != nil || curTarget != rawTarget {
		return "skipped_foreign", false, "", nil
	}

	if err := root.Remove(linkBase); err != nil {
		return "", false, "", err
	}
	if err := os.Symlink(stablePath, symlinkPath); err != nil {
		if errors.Is(err, os.ErrExist) {
			return "skipped_foreign", false, "", nil
		}
		return "", false, "", err
	}
	return "repaired", false, rawTarget, nil
}

func (m *PathManager) rollbackSymlinkBestEffort(symlinkPath, stablePath string, createdNew bool, repairedOldTarget string) {
	_ = m.rollbackSymlinkChecked(symlinkPath, stablePath, createdNew, repairedOldTarget)
}

func (m *PathManager) rollbackSymlinkChecked(symlinkPath, stablePath string, createdNew bool, repairedOldTarget string) error {
	if !createdNew && repairedOldTarget == "" {
		return nil
	}
	linkDir := filepath.Dir(symlinkPath)
	linkBase := filepath.Base(symlinkPath)
	root, err := OpenPinnedRoot(linkDir)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()

	fi, err := root.Lstat(linkBase)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) && createdNew {
			return nil
		}
		return err
	}
	if fi.Mode()&os.ModeSymlink == 0 {
		return errors.New("symlink drifted to non-symlink before rollback")
	}
	rawTarget, err := os.Readlink(symlinkPath)
	if err != nil || rawTarget != stablePath {
		return errors.New("symlink target drifted before rollback")
	}
	if err := root.Remove(linkBase); err != nil {
		return err
	}
	if repairedOldTarget != "" {
		return os.Symlink(repairedOldTarget, symlinkPath)
	}
	return nil
}

func upsertRCEntry(list []port.FrozenRCEntry, entry port.FrozenRCEntry) []port.FrozenRCEntry {
	wantKey := canonicalPathKey(entry.Path)
	for i := range list {
		if canonicalPathKey(list[i].Path) == wantKey {
			list[i] = entry
			return list
		}
	}
	return append(list, entry)
}

// RepairManagedSymlinkIfOwned repairs a missing or broken POSIX symlink ONLY if registered in .agent-hud-path-managed.json.
// It never writes shell rc files or the Windows registry.
func (m *PathManager) RepairManagedSymlinkIfOwned(ctx context.Context, env map[string]string) (port.PathConfigReport, error) {
	return m.repairManagedSymlink(ctx, env, nil)
}

// RepairManagedSymlinkForUpdate repairs a registered POSIX symlink inside L1a -> L1b -> publish.flock -> PATH Shared Lock
// after verifying the live stable binary digest still matches expected.SHA256.
func (m *PathManager) RepairManagedSymlinkForUpdate(ctx context.Context, env map[string]string, expected port.ExpectedBinaryIdentity) (port.PathConfigReport, error) {
	return m.repairManagedSymlink(ctx, env, &expected)
}

func (m *PathManager) repairManagedSymlink(ctx context.Context, env map[string]string, expected *port.ExpectedBinaryIdentity) (port.PathConfigReport, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	goos := m.effectiveGOOS()
	shell := detectPathShell(env, goos)
	dd, ddErr := ValidateDataDirEnv(env)
	stablePath := ""
	if ddErr == nil && dd != "" {
		stablePath = filepath.Join(dd, "bin", binaryNameForOS(goos))
	}
	rep := newBasePathReport("install", goos, shell, stablePath)

	if goos == "windows" {
		rep.OK = true
		rep.Action = "skipped"
		rep.Reason = "not_applicable"
		rep.SymlinkAction = "not_applicable"
		return rep, nil
	}
	if isNoModifyPathEnv(env) {
		rep.OK = true
		rep.Action = "skipped"
		rep.Reason = "opt_out"
		return rep, nil
	}
	if ddErr != nil || dd == "" {
		rep.Action = "failed"
		rep.Reason = "invalid_data_dir"
		rep.Error = ddErr.Error()
		return rep, ddErr
	}
	if IsRepoOverlapDir(dd) {
		rep.OK = true
		rep.Action = "skipped"
		rep.Reason = "repo_overlap"
		return rep, nil
	}

	var wantSHA string
	if expected != nil {
		wantSHA = strings.ToLower(strings.TrimSpace(expected.SHA256))
		if !isHex64(wantSHA) {
			err := errors.New("RepairManagedSymlinkForUpdate requires valid 64-hex expected SHA-256")
			rep.Action = "failed"
			rep.Reason = "invalid_expected_sha"
			rep.Error = err.Error()
			return rep, err
		}
	}

	binDir := filepath.Join(dd, "bin")
	fiBin, binStatErr := os.Lstat(binDir)
	if binStatErr != nil {
		if errors.Is(binStatErr, os.ErrNotExist) {
			rep.OK = true
			rep.Action = "skipped"
			if expected != nil {
				rep.Reason = "superseded"
			} else {
				rep.Reason = "not_managed"
			}
			return rep, nil
		}
		rep.Action = "failed"
		rep.Reason = "bin_dir_inaccessible"
		rep.Error = binStatErr.Error()
		return rep, binStatErr
	}
	if fiBin.Mode()&os.ModeSymlink != 0 || !fiBin.IsDir() {
		err := fmt.Errorf("managed bin directory %s is not a real directory", binDir)
		rep.Action = "failed"
		rep.Reason = "invalid_bin_dir"
		rep.Error = err.Error()
		return rep, err
	}
	// Pre-check POSIX directory readability (+r) and traversability (+x) before reading
	// metadata or acquiring locks so 0000/0100/0600 binDir is accurately classified as
	// bin_dir_inaccessible rather than corrupt_metadata or stable_binary_missing.
	if dirF, openErr := os.Open(binDir); openErr != nil {
		rep.Action = "failed"
		rep.Reason = "bin_dir_inaccessible"
		rep.Error = openErr.Error()
		return rep, openErr
	} else {
		_ = dirF.Close()
	}
	if _, travErr := os.Lstat(binDir + string(os.PathSeparator) + "."); travErr != nil {
		rep.Action = "failed"
		rep.Reason = "bin_dir_inaccessible"
		rep.Error = travErr.Error()
		return rep, travErr
	}

	// For doctor --fix (expected == nil), fail fast read-only when PATH is not registered or
	// stable binary is absent so we never contend with locks unnecessarily; corrupt/unreadable
	// metadata fails explicitly rather than collapsing into not_managed.
	if expected == nil {
		prevMeta, hasPrev, metaErr := readManagedPathMetadata(binDir)
		if metaErr != nil {
			rep.Action = "failed"
			rep.Reason = "corrupt_metadata"
			rep.Error = metaErr.Error()
			return rep, metaErr
		}
		if !hasPrev || prevMeta.SymlinkPath == "" {
			rep.OK = true
			rep.Action = "skipped"
			rep.Reason = "not_managed"
			return rep, nil
		}
		if fiStable, sErr := os.Lstat(stablePath); sErr != nil || fiStable.Mode()&os.ModeSymlink != 0 || !fiStable.Mode().IsRegular() || !isExecutableRegularFile(stablePath, goos) {
			rep.OK = true
			rep.Action = "skipped"
			rep.Reason = "stable_binary_missing"
			return rep, nil
		}
	}

	unlock, err := acquirePathLocks(ctx, env, goos, dd, binDir, true)
	if err != nil {
		rep.Action = "failed"
		if errors.Is(err, port.ErrUninstallInProgress) {
			rep.Reason = "uninstall_in_progress"
		} else {
			rep.Reason = "lock_error"
		}
		rep.Error = err.Error()
		return rep, err
	}
	defer unlock()

	// Check stable binary identity & managed ownership inside locks.
	var stableSHA string
	if expected != nil {
		matched, vErr := VerifyStableBinaryIdentityLocked(binDir, goos, wantSHA)
		if vErr != nil || !matched {
			rep.OK = true
			rep.Action = "skipped"
			rep.Reason = "superseded"
			return rep, nil
		}
		stableSHA = wantSHA
	} else {
		fiStable, sErr := os.Lstat(stablePath)
		if sErr != nil || fiStable.Mode()&os.ModeSymlink != 0 || !fiStable.Mode().IsRegular() || !isExecutableRegularFile(stablePath, goos) {
			rep.OK = true
			rep.Action = "skipped"
			rep.Reason = "stable_binary_missing"
			return rep, nil
		}
		var rErr error
		stableSHA, _, rErr = fileSHA256(stablePath)
		if rErr != nil {
			rep.Action = "failed"
			rep.Reason = "read_binary_failed"
			rep.Error = rErr.Error()
			return rep, rErr
		}
	}

	prevMeta, hasPrev, metaErr := readManagedPathMetadata(binDir)
	if metaErr != nil {
		rep.Action = "failed"
		rep.Reason = "corrupt_metadata"
		rep.Error = metaErr.Error()
		return rep, metaErr
	}
	if !hasPrev || prevMeta.SymlinkPath == "" {
		rep.OK = true
		rep.Action = "skipped"
		rep.Reason = "not_managed"
		return rep, nil
	}
	rep.SymlinkPath = prevMeta.SymlinkPath

	if err := os.MkdirAll(filepath.Dir(prevMeta.SymlinkPath), 0o750); err != nil {
		rep.Action = "failed"
		rep.Reason = "mkdir_failed"
		rep.Error = err.Error()
		return rep, err
	}

	symlinkAction, createdNew, repairedOld, linkErr := m.ensurePOSIXSymlink(prevMeta.SymlinkPath, stablePath, prevMeta, true)
	if linkErr != nil {
		rep.Action = "failed"
		rep.Reason = "symlink_failed"
		rep.Error = linkErr.Error()
		return rep, linkErr
	}
	rep.SymlinkAction = symlinkAction

	switch symlinkAction {
	case "created", "repaired":
		livePubGen := readLiveBinaryPublishGenID(binDir, binaryNameForOS(goos), stableSHA)
		genID, gErr := m.computeNextInstallGenID(prevMeta, true, stableSHA, livePubGen)
		if gErr == nil {
			prevMeta.InstallGenID = genID
			prevMeta.BinarySHA256 = stableSHA
			prevMeta.BinaryPublishGenID = livePubGen
			prevMeta.SymlinkTarget = stablePath
			if wErr := writeManagedPathMetadata(binDir, prevMeta); wErr != nil {
				m.rollbackSymlinkBestEffort(prevMeta.SymlinkPath, stablePath, createdNew, repairedOld)
				rep.Action = "failed"
				rep.Reason = "write_metadata_failed"
				rep.Error = wErr.Error()
				return rep, wErr
			}
		}
		rep.OK = true
		rep.Action = "installed"
		return rep, nil
	case "up_to_date":
		rep.OK = true
		rep.Action = "up_to_date"
		return rep, nil
	default:
		rep.OK = true
		rep.Action = "skipped"
		rep.Reason = "skipped_foreign"
		rep.PreservedPaths = append(rep.PreservedPaths, prevMeta.SymlinkPath)
		return rep, nil
	}
}

// UninstallPath removes managed PATH integrations (never blocked by AGENT_HUD_NO_MODIFY_PATH).
func (m *PathManager) UninstallPath(ctx context.Context, env map[string]string) (port.PathConfigReport, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	goos := m.effectiveGOOS()
	shell := detectPathShell(env, goos)
	dd, ddErr := ValidateDataDirEnv(env)
	stablePath := ""
	if ddErr == nil && dd != "" {
		stablePath = filepath.Join(dd, "bin", binaryNameForOS(goos))
	}
	rep := newBasePathReport("uninstall", goos, shell, stablePath)

	if ddErr != nil || dd == "" {
		rep.OK = true
		rep.Action = "skipped"
		rep.Reason = "invalid_data_dir"
		return rep, nil
	}

	binDir := filepath.Join(dd, "bin")
	binExists := false
	if fi, err := os.Lstat(binDir); err == nil && fi.IsDir() {
		binExists = true
	}
	if !binExists {
		rep.OK = true
		rep.Action = "skipped"
		rep.Reason = "not_managed"
		return rep, nil
	}

	unlock, err := acquirePathLocks(ctx, env, goos, dd, binDir, true)
	if err != nil {
		rep.Action = "failed"
		if errors.Is(err, port.ErrUninstallInProgress) {
			rep.Reason = "uninstall_in_progress"
		} else {
			rep.Reason = "lock_error"
		}
		rep.Error = err.Error()
		return rep, err
	}
	locksReleased := false
	releaseLocks := func() {
		if !locksReleased {
			locksReleased = true
			unlock()
		}
	}
	defer releaseLocks()

	meta, hasMeta, metaErr := readManagedPathMetadata(binDir)
	if metaErr != nil {
		rep.Action = "failed"
		rep.Reason = "corrupt_path_metadata"
		rep.Error = metaErr.Error()
		return rep, metaErr
	}
	if !hasMeta {
		rep.OK = true
		rep.Action = "skipped"
		rep.Reason = "not_managed"
		return rep, nil
	}

	manifest := metadataToFrozenManifest(meta)
	rep, needBroadcast, winStore, err := m.performUninstallLocked(env, goos, binDir, stablePath, manifest, rep)
	if err == nil {
		// Remove path metadata file when no hard I/O failure occurred.
		_ = RemoveRegularFilePinned(binDir, managedPathMetadataFile)
	}
	releaseLocks()

	if needBroadcast && winStore != nil {
		sent, _ := winStore.BroadcastEnvChange(ctx)
		rep.BroadcastSent = sent
	}
	return rep, err
}

// UninstallPathForUninstall cleans frozen PATH entries while caller already holds L1a EX, L1b EX, and publish.flock.
// It acquires ONLY the lowest-order PATH Shared Lock and NEVER re-acquires upstream locks.
func (m *PathManager) UninstallPathForUninstall(env map[string]string, opts port.PathUninstallOptions) (port.PathConfigReport, error) {
	rep, broadcastFn, err := m.uninstallPathForUninstallDeferred(env, opts)
	if broadcastFn != nil {
		rep.BroadcastSent = broadcastFn()
	}
	return rep, err
}

// uninstallPathForUninstallDeferred performs PATH uninstall under PATH Shared Lock and returns an
// optional Windows WM_SETTINGCHANGE broadcaster so UninstallCleaner can invoke it strictly AFTER
// releasing bin/agent-hud-publish.flock.
func (m *PathManager) uninstallPathForUninstallDeferred(env map[string]string, opts port.PathUninstallOptions) (port.PathConfigReport, func() bool, error) {
	goos := m.effectiveGOOS()
	shell := detectPathShell(env, goos)
	stablePath := opts.FrozenStableBinaryPath
	if stablePath == "" && opts.DataLease != nil && opts.DataLease.DataDir() != "" {
		stablePath = filepath.Join(opts.DataLease.DataDir(), "bin", binaryNameForOS(goos))
	}
	rep := newBasePathReport("uninstall", goos, shell, stablePath)

	if opts.DataLease == nil || opts.DataLease.DataDir() == "" {
		err := errors.New("UninstallPathForUninstall requires an active DataExclusiveLease")
		rep.Action = "failed"
		rep.Reason = "missing_data_lease"
		rep.Error = err.Error()
		return rep, nil, err
	}

	binDir := filepath.Join(opts.DataLease.DataDir(), "bin")
	manifest := opts.FrozenPath
	if manifest == nil {
		rep.OK = true
		rep.Action = "skipped"
		rep.Reason = "not_managed"
		return rep, nil, nil
	}

	sharedLockPath, err := pathSharedLockPath(env, goos)
	if err != nil {
		rep.Action = "failed"
		rep.Reason = "lock_error"
		rep.Error = err.Error()
		return rep, nil, err
	}
	uShared, acq, err := acquireFlockWithWait(context.Background(), sharedLockPath, 5*time.Second)
	if err != nil || !acq {
		if err == nil {
			err = errors.New("PATH shared resource lock busy")
		}
		rep.Action = "failed"
		rep.Reason = "lock_error"
		rep.Error = err.Error()
		return rep, nil, err
	}
	released := false
	releaseShared := func() {
		if !released {
			released = true
			uShared()
		}
	}
	defer releaseShared()

	rep, needBroadcast, winStore, err := m.performUninstallLocked(env, goos, binDir, stablePath, manifest, rep)
	releaseShared()

	var broadcastFn func() bool
	if needBroadcast && winStore != nil {
		ws := winStore
		broadcastFn = func() bool {
			sent, _ := ws.BroadcastEnvChange(context.Background())
			return sent
		}
	}
	return rep, broadcastFn, err
}

func (m *PathManager) performUninstallLocked(
	env map[string]string,
	goos, binDir, stablePath string,
	manifest *port.FrozenPathManifest,
	rep port.PathConfigReport,
) (port.PathConfigReport, bool, WinEnvPathStore, error) {
	if goos == "windows" {
		rep.SymlinkAction = "not_applicable"
		if manifest.WindowsUserPath == nil {
			rep.OK = true
			rep.Action = "skipped"
			return rep, false, nil, nil
		}
		entry := manifest.WindowsUserPath.Entry
		rep.WindowsUserPath = entry
		if !manifest.WindowsUserPath.AddedByAgentHUD {
			rep.OK = true
			rep.Action = "skipped"
			rep.WindowsPathAction = "skipped_foreign"
			rep.PreservedPaths = append(rep.PreservedPaths, entry)
			rep.ManualFollowups = append(rep.ManualFollowups, fmt.Sprintf("Preserved pre-existing Windows PATH entry: %s", entry))
			return rep, false, nil, nil
		}
		winStore, err := m.resolveWinStore()
		if err != nil {
			rep.Action = "failed"
			rep.Reason = "registry_unavailable"
			rep.Error = err.Error()
			return rep, false, nil, err
		}
		origVal, origType, exists, err := winStore.ReadUserPath()
		if err != nil {
			rep.Action = "failed"
			rep.Reason = "registry_read_failed"
			rep.Error = err.Error()
			return rep, false, nil, err
		}
		if !exists || origVal == "" {
			rep.OK = true
			rep.Action = "skipped"
			rep.WindowsPathAction = "already_absent"
			return rep, false, nil, nil
		}
		wantNorm := normalizeWindowsPathEntry(entry, WinRegSZ, env)
		parts := splitWindowsPathEntries(origVal)
		kept := make([]string, 0, len(parts))
		removedAny := false
		for _, p := range parts {
			if normalizeWindowsPathEntry(p, origType, env) == wantNorm {
				removedAny = true
				continue
			}
			kept = append(kept, p)
		}
		if !removedAny {
			rep.OK = true
			rep.Action = "skipped"
			rep.WindowsPathAction = "already_absent"
			return rep, false, nil, nil
		}
		newVal := strings.Join(kept, ";")
		if err := winStore.WriteUserPath(newVal, origType); err != nil {
			rep.Action = "failed"
			rep.Reason = "registry_write_failed"
			rep.Error = err.Error()
			return rep, false, nil, err
		}
		rbVal, rbType, _, rbErr := winStore.ReadUserPath()
		if rbErr != nil || rbVal != newVal || rbType != origType {
			err := errors.New("windows registry PATH removal readback verification failed")
			rep.Action = "failed"
			rep.Reason = "registry_verify_failed"
			rep.Error = err.Error()
			return rep, false, nil, err
		}
		rep.OK = true
		rep.Action = "removed"
		rep.WindowsPathAction = "removed"
		return rep, true, winStore, nil
	}

	// POSIX uninstall.
	removedAny := false
	hadCorruptMarker := false

	if manifest.SymlinkPath != "" {
		rep.SymlinkPath = manifest.SymlinkPath
		linkDir := filepath.Dir(manifest.SymlinkPath)
		linkBase := filepath.Base(manifest.SymlinkPath)
		root, oErr := OpenPinnedRoot(linkDir)
		if oErr != nil {
			if !errors.Is(oErr, os.ErrNotExist) {
				rep.Action = "failed"
				rep.Reason = "symlink_uninstall_failed"
				rep.Error = oErr.Error()
				return rep, false, nil, oErr
			}
			rep.SymlinkAction = "already_absent"
		} else {
			fi, lErr := root.Lstat(linkBase)
			if lErr != nil {
				if errors.Is(lErr, os.ErrNotExist) {
					rep.SymlinkAction = "already_absent"
				} else {
					_ = root.Close()
					rep.Action = "failed"
					rep.Reason = "symlink_uninstall_failed"
					rep.Error = lErr.Error()
					return rep, false, nil, lErr
				}
			} else if fi.Mode()&os.ModeSymlink == 0 {
				rep.SymlinkAction = "skipped_foreign"
				rep.PreservedPaths = append(rep.PreservedPaths, manifest.SymlinkPath)
				rep.ManualFollowups = append(rep.ManualFollowups, fmt.Sprintf("Preserved non-managed file at %s", manifest.SymlinkPath))
			} else {
				rawTarget, rErr := os.Readlink(manifest.SymlinkPath)
				owned := rErr == nil && (rawTarget == manifest.SymlinkTarget ||
					(stablePath != "" && (rawTarget == stablePath || samePathOrFile(manifest.SymlinkPath, stablePath))))
				if !owned {
					rep.SymlinkAction = "skipped_foreign"
					rep.PreservedPaths = append(rep.PreservedPaths, manifest.SymlinkPath)
					rep.ManualFollowups = append(rep.ManualFollowups, fmt.Sprintf("Preserved third-party symlink at %s", manifest.SymlinkPath))
				} else {
					if m != nil && m.beforeSymlinkRemoveHook != nil {
						m.beforeSymlinkRemoveHook(manifest.SymlinkPath)
					}
					curFi, cErr := root.Lstat(linkBase)
					curTarget, ctErr := os.Readlink(manifest.SymlinkPath)
					if cErr != nil || curFi.Mode()&os.ModeSymlink == 0 || !os.SameFile(fi, curFi) || ctErr != nil || curTarget != rawTarget {
						rep.SymlinkAction = "skipped_foreign"
						rep.PreservedPaths = append(rep.PreservedPaths, manifest.SymlinkPath)
						rep.ManualFollowups = append(rep.ManualFollowups, fmt.Sprintf("Preserved concurrently replaced entry at %s", manifest.SymlinkPath))
					} else if rmErr := root.Remove(linkBase); rmErr != nil && !errors.Is(rmErr, os.ErrNotExist) {
						_ = root.Close()
						rep.Action = "failed"
						rep.Reason = "symlink_uninstall_failed"
						rep.Error = rmErr.Error()
						return rep, false, nil, rmErr
					} else {
						rep.SymlinkAction = "removed"
						removedAny = true
					}
				}
			}
			_ = root.Close()
		}
	}

	for _, rce := range manifest.RCFiles {
		if rce.Path == "" {
			continue
		}
		rep.RCFiles = append(rep.RCFiles, rce.Path)
		st, rcErr := m.uninstallPOSIXRCEntry(rce)
		if rcErr != nil {
			rep.Action = "failed"
			rep.Reason = "rc_uninstall_failed"
			rep.Error = rcErr.Error()
			return rep, false, nil, rcErr
		}
		switch st {
		case "removed":
			removedAny = true
			if rep.RCAction == "" || rep.RCAction == "already_absent" {
				rep.RCAction = "removed"
			}
		case "already_absent":
			if rep.RCAction == "" {
				rep.RCAction = "already_absent"
			}
		case "skipped_corrupt_marker":
			hadCorruptMarker = true
			rep.RCAction = "skipped_corrupt_marker"
			rep.PreservedPaths = append(rep.PreservedPaths, rce.Path)
			rep.ManualFollowups = append(rep.ManualFollowups, fmt.Sprintf("Corrupt agent-hud marker block in %s; inspect and remove manually", rce.Path))
		default:
			rep.RCAction = st
			rep.PreservedPaths = append(rep.PreservedPaths, rce.Path)
			rep.ManualFollowups = append(rep.ManualFollowups, fmt.Sprintf("Preserved %s (%s); remove agent-hud PATH block manually if desired", rce.Path, st))
		}
	}

	rep.OK = true
	if hadCorruptMarker {
		rep.Action = "manual_required"
		rep.Reason = "skipped_corrupt_marker"
	} else if removedAny {
		rep.Action = "removed"
	} else {
		rep.Action = "skipped"
	}
	return rep, false, nil, nil
}
