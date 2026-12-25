//go:build !windows

package paths

import (
	"errors"
	"os"
	"syscall"
)

func defaultWinEnvPathStore() WinEnvPathStore {
	return nil
}

func isHardlinkUnsupportedErr(err error) bool {
	if err == nil || errors.Is(err, os.ErrExist) {
		return false
	}
	return errors.Is(err, errors.ErrUnsupported) ||
		errors.Is(err, syscall.ENOTSUP) ||
		errors.Is(err, syscall.ENOSYS) ||
		errors.Is(err, syscall.EPERM) ||
		errors.Is(err, syscall.EXDEV)
}
