//go:build !windows

package paths

import (
	"errors"
	"syscall"
)

func probePIDLiveness(pid int) LockLiveness {
	if pid <= 0 {
		return LockUnknown
	}
	err := syscall.Kill(pid, 0)
	if err == nil {
		return LockAlive
	}
	if errors.Is(err, syscall.ESRCH) {
		return LockDead
	}
	if errors.Is(err, syscall.EPERM) {
		return LockUnknown
	}
	return LockUnknown
}

func isTransientLockCreateErr(_ error) bool {
	return false
}
