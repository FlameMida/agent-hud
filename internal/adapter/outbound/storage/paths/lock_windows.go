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
