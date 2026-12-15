//go:build windows

package paths

import (
	"errors"

	"golang.org/x/sys/windows"
)

const windowsStillActive uint32 = 259

func probePIDLiveness(pid int) LockLiveness {
	if pid <= 0 {
		return LockUnknown
	}
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		if errors.Is(err, windows.ERROR_ACCESS_DENIED) {
			return LockUnknown
		}
		if errors.Is(err, windows.ERROR_INVALID_PARAMETER) {
			return LockDead
		}
		return LockUnknown
	}
	defer func() { _ = windows.CloseHandle(h) }()

	var exitCode uint32
	if err := windows.GetExitCodeProcess(h, &exitCode); err != nil {
		return LockUnknown
	}
	if exitCode == windowsStillActive {
		return LockAlive
	}
	return LockDead
}

// isTransientLockCreateErr reports Win32 errors that occur transiently when racing
// O_CREATE|O_EXCL against a concurrent lock unlink/read (e.g. STATUS_DELETE_PENDING
// surfaces as ERROR_ACCESS_DENIED until the reader closes its handle).
func isTransientLockCreateErr(err error) bool {
	return errors.Is(err, windows.ERROR_ACCESS_DENIED) ||
		errors.Is(err, windows.ERROR_SHARING_VIOLATION) ||
		errors.Is(err, windows.ERROR_LOCK_VIOLATION)
}
