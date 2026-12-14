//go:build windows

package paths

import (
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"unsafe"
)

const (
	winLockfileFailImmediately = 0x00000001
	winLockfileExclusiveLock   = 0x00000002
	winErrLockViolation        = syscall.Errno(33)
	winErrIOPending            = syscall.Errno(997)
)

var (
	kernel32DLL   = syscall.NewLazyDLL("kernel32.dll")
	procLockEx    = kernel32DLL.NewProc("LockFileEx")
	procUnlockEx  = kernel32DLL.NewProc("UnlockFileEx")
)

// TryAcquireFileLock attempts a non-blocking OS-kernel exclusive lock on lockPath via LockFileEx.
// If another process or handle holds the lock, it returns (nil, false, nil) immediately.
func TryAcquireFileLock(lockPath string) (unlock func(), acquired bool, err error) {
	if lockPath == "" {
		return nil, false, os.ErrInvalid
	}
	if err := os.MkdirAll(filepath.Dir(lockPath), 0o700); err != nil {
		return nil, false, err
	}
	f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, false, err
	}

	var ol syscall.Overlapped
	r1, _, callErr := procLockEx.Call(
		uintptr(f.Fd()),
		uintptr(winLockfileExclusiveLock|winLockfileFailImmediately),
		0,
		1,
		0,
		uintptr(unsafe.Pointer(&ol)),
	)
	if r1 == 0 {
		_ = f.Close()
		if callErr == winErrLockViolation || callErr == winErrIOPending {
			return nil, false, nil
		}
		return nil, false, callErr
	}

	var once sync.Once
	return func() {
		once.Do(func() {
			var uol syscall.Overlapped
			_, _, _ = procUnlockEx.Call(
				uintptr(f.Fd()),
				0,
				1,
				0,
				uintptr(unsafe.Pointer(&uol)),
			)
			_ = f.Close()
		})
	}, true, nil
}
