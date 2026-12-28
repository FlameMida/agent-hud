//go:build !windows

package paths

import (
	"errors"
	"os"
	"syscall"

	"github.com/FlameMida/agent-hud/internal/port"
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

func captureFrozenFileIdentity(path string) (*port.FrozenFileIdentity, error) {
	fi, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if fi.Mode()&os.ModeSymlink != 0 || !fi.Mode().IsRegular() {
		return nil, errors.New("file identity capture requires a regular non-symlink file")
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok || st == nil {
		return &port.FrozenFileIdentity{Captured: false}, nil
	}
	return &port.FrozenFileIdentity{
		Captured:        true,
		Dev:             uint64(st.Dev),
		Ino:             uint64(st.Ino),
		Size:            fi.Size(),
		ModTimeUnixNano: fi.ModTime().UnixNano(),
	}, nil
}
