package agydb

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/paths"
)

var (
	// ErrInvalidConvID indicates a malformed or multi-segment conversation identifier.
	ErrInvalidConvID = errors.New("agydb: invalid conversation id")
	// ErrNonEmptyJournal indicates an active rollback journal exists and reading must fail closed.
	ErrNonEmptyJournal = errors.New("agydb: non-empty rollback journal")
	// ErrPathEscape indicates symlink/reparse/directory identity violation.
	ErrPathEscape = errors.New("agydb: path escape or directory swap detected")
)

var (
	// Test-only hooks for deterministic race/retry injection.
	testHookMu               sync.RWMutex
	testAfterPinCLIRootHook  func()
	testBeforePostVerifyHook func(attempt int)
)

func setTestAfterPinCLIRootHook(fn func()) func() {
	testHookMu.Lock()
	prev := testAfterPinCLIRootHook
	testAfterPinCLIRootHook = fn
	testHookMu.Unlock()
	return prev
}

func runTestAfterPinCLIRootHook() {
	testHookMu.RLock()
	fn := testAfterPinCLIRootHook
	testHookMu.RUnlock()
	if fn != nil {
		fn()
	}
}

func setTestBeforePostVerifyHook(fn func(attempt int)) func(attempt int) {
	testHookMu.Lock()
	prev := testBeforePostVerifyHook
	testBeforePostVerifyHook = fn
	testHookMu.Unlock()
	return prev
}

func runTestBeforePostVerifyHook(attempt int) {
	testHookMu.RLock()
	fn := testBeforePostVerifyHook
	testHookMu.RUnlock()
	if fn != nil {
		fn(attempt)
	}
}

// ValidateConvID enforces a safe single-segment conversation identifier.
func ValidateConvID(convID string) error {
	if convID == "" || convID == "." || convID == ".." || len(convID) > 255 {
		return ErrInvalidConvID
	}
	if strings.ContainsAny(convID, `/\`) {
		return ErrInvalidConvID
	}
	for i := 0; i < len(convID); i++ {
		if convID[i] < 0x20 || convID[i] == 0x7f {
			return ErrInvalidConvID
		}
	}
	return nil
}

type pinnedConvDir struct {
	cliDir       string
	convID       string
	cliRoot      *os.Root
	convRoot     *os.Root
	cliRootInfo  os.FileInfo
	convRootInfo os.FileInfo
}

func openPinnedConvDir(cliDir, convID string) (*pinnedConvDir, error) {
	if err := ValidateConvID(convID); err != nil {
		return nil, err
	}
	if strings.TrimSpace(cliDir) == "" || !filepath.IsAbs(cliDir) {
		return nil, fmt.Errorf("%w: cliDir must be absolute", ErrPathEscape)
	}
	cleanCLI := filepath.Clean(cliDir)

	cliLstat, err := os.Lstat(cleanCLI)
	if err != nil {
		return nil, err
	}
	if cliLstat.Mode()&os.ModeSymlink != 0 || !cliLstat.IsDir() {
		return nil, fmt.Errorf("%w: cliDir is not a real directory", ErrPathEscape)
	}
	if err := checkNotReparsePointInfo(cliLstat); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrPathEscape, err)
	}

	cliRoot, err := paths.OpenPinnedRoot(cleanCLI)
	if err != nil {
		return nil, err
	}
	cliRootInfo, err := cliRoot.Stat(".")
	if err != nil {
		_ = cliRoot.Close()
		return nil, err
	}
	if cliRootInfo.Mode()&os.ModeSymlink != 0 || !cliRootInfo.IsDir() || !os.SameFile(cliLstat, cliRootInfo) {
		_ = cliRoot.Close()
		return nil, fmt.Errorf("%w: cliDir identity mismatch", ErrPathEscape)
	}
	if err := checkNotReparsePointInfo(cliRootInfo); err != nil {
		_ = cliRoot.Close()
		return nil, fmt.Errorf("%w: %v", ErrPathEscape, err)
	}

	runTestAfterPinCLIRootHook()

	convLstat, err := cliRoot.Lstat("conversations")
	if err != nil {
		_ = cliRoot.Close()
		return nil, err
	}
	if convLstat.Mode()&os.ModeSymlink != 0 || !convLstat.IsDir() {
		_ = cliRoot.Close()
		return nil, fmt.Errorf("%w: conversations is not a real directory", ErrPathEscape)
	}
	if err := checkNotReparsePointInfo(convLstat); err != nil {
		_ = cliRoot.Close()
		return nil, fmt.Errorf("%w: %v", ErrPathEscape, err)
	}

	convRoot, err := cliRoot.OpenRoot("conversations")
	if err != nil {
		_ = cliRoot.Close()
		return nil, err
	}
	convRootInfo, err := convRoot.Stat(".")
	if err != nil {
		_ = convRoot.Close()
		_ = cliRoot.Close()
		return nil, err
	}
	if convRootInfo.Mode()&os.ModeSymlink != 0 || !convRootInfo.IsDir() || !os.SameFile(convLstat, convRootInfo) {
		_ = convRoot.Close()
		_ = cliRoot.Close()
		return nil, fmt.Errorf("%w: conversations identity mismatch", ErrPathEscape)
	}
	if err := checkNotReparsePointInfo(convRootInfo); err != nil {
		_ = convRoot.Close()
		_ = cliRoot.Close()
		return nil, fmt.Errorf("%w: %v", ErrPathEscape, err)
	}

	return &pinnedConvDir{
		cliDir:       cleanCLI,
		convID:       convID,
		cliRoot:      cliRoot,
		convRoot:     convRoot,
		cliRootInfo:  cliRootInfo,
		convRootInfo: convRootInfo,
	}, nil
}

func (p *pinnedConvDir) Close() {
	if p == nil {
		return
	}
	if p.convRoot != nil {
		_ = p.convRoot.Close()
		p.convRoot = nil
	}
	if p.cliRoot != nil {
		_ = p.cliRoot.Close()
		p.cliRoot = nil
	}
}

func (p *pinnedConvDir) openRegularRO(name string) (*os.File, os.FileInfo, error) {
	lstat, err := p.convRoot.Lstat(name)
	if err != nil {
		return nil, nil, err
	}
	if lstat.Mode()&os.ModeSymlink != 0 || !lstat.Mode().IsRegular() {
		return nil, nil, fmt.Errorf("%w: %s is not a regular file", ErrPathEscape, name)
	}
	if err := checkNotReparsePointInfo(lstat); err != nil {
		return nil, nil, fmt.Errorf("%w: %v", ErrPathEscape, err)
	}
	f, err := p.convRoot.OpenFile(name, os.O_RDONLY, 0)
	if err != nil {
		return nil, nil, err
	}
	fstat, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, nil, err
	}
	if fstat.Mode()&os.ModeSymlink != 0 || !fstat.Mode().IsRegular() || !os.SameFile(lstat, fstat) {
		_ = f.Close()
		return nil, nil, fmt.Errorf("%w: %s identity changed during open", ErrPathEscape, name)
	}
	if err := checkNotReparsePointFile(f); err != nil {
		_ = f.Close()
		return nil, nil, fmt.Errorf("%w: %v", ErrPathEscape, err)
	}
	return f, fstat, nil
}

func (p *pinnedConvDir) checkNoNonEmptyJournal() error {
	jName := p.convID + ".db-journal"
	jInfo, err := p.convRoot.Lstat(jName)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	if jInfo.Mode()&os.ModeSymlink != 0 || !jInfo.Mode().IsRegular() {
		return ErrNonEmptyJournal
	}
	if err := checkNotReparsePointInfo(jInfo); err != nil {
		return ErrNonEmptyJournal
	}
	if jInfo.Size() > 0 {
		return ErrNonEmptyJournal
	}
	return nil
}

func (p *pinnedConvDir) verifyDirsUnchanged() error {
	curCLI, err := os.Lstat(p.cliDir)
	if err != nil {
		return err
	}
	if curCLI.Mode()&os.ModeSymlink != 0 || !curCLI.IsDir() || !os.SameFile(p.cliRootInfo, curCLI) {
		return fmt.Errorf("%w: cliDir changed during scan", ErrPathEscape)
	}
	if err := checkNotReparsePointInfo(curCLI); err != nil {
		return fmt.Errorf("%w: %v", ErrPathEscape, err)
	}

	curConv, err := p.cliRoot.Lstat("conversations")
	if err != nil {
		return err
	}
	if curConv.Mode()&os.ModeSymlink != 0 || !curConv.IsDir() || !os.SameFile(p.convRootInfo, curConv) {
		return fmt.Errorf("%w: conversations dir changed during scan", ErrPathEscape)
	}
	if err := checkNotReparsePointInfo(curConv); err != nil {
		return fmt.Errorf("%w: %v", ErrPathEscape, err)
	}
	return nil
}
