//go:build !windows

package daemon

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

func ensurePrivateSocketDir(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	fi, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if fi.Mode()&os.ModeSymlink != 0 || !fi.IsDir() {
		return fmt.Errorf("socket directory %s must be a real directory, not a symlink", dir)
	}
	if stat, ok := fi.Sys().(*syscall.Stat_t); ok {
		if int(stat.Uid) != os.Getuid() {
			return fmt.Errorf("socket directory %s is owned by uid %d, expected %d", dir, stat.Uid, os.Getuid())
		}
	}
	if fi.Mode().Perm()&0o077 != 0 {
		//nolint:gosec // G302: private socket directory requires 0700 owner execute bit for traversal.
		if err := os.Chmod(dir, 0o700); err != nil {
			return err
		}
	}
	return nil
}

func listenLocal(socketPath string) (net.Listener, func() error, error) {
	if err := ensurePrivateSocketDir(filepath.Dir(socketPath)); err != nil {
		return nil, nil, err
	}
	ln, err := net.Listen("unix", socketPath)
	if err != nil {
		return nil, nil, err
	}
	if uln, ok := ln.(*net.UnixListener); ok {
		uln.SetUnlinkOnClose(false)
	}
	if err := os.Chmod(socketPath, 0o600); err != nil {
		_ = ln.Close()
		_ = os.Remove(socketPath)
		return nil, nil, err
	}
	ownedInfo, _ := os.Lstat(socketPath)

	cleanup := func() error {
		if ownedInfo != nil {
			if curInfo, sErr := os.Lstat(socketPath); sErr == nil && os.SameFile(ownedInfo, curInfo) {
				if rmErr := os.Remove(socketPath); rmErr != nil && !os.IsNotExist(rmErr) {
					return rmErr
				}
			}
		}
		return nil
	}
	return ln, cleanup, nil
}

func isEndpointMissing(socketPath string, dialErr error) bool {
	if errors.Is(dialErr, os.ErrNotExist) || errors.Is(dialErr, syscall.ENOENT) {
		_, err := os.Lstat(socketPath)
		return os.IsNotExist(err)
	}
	_, err := os.Lstat(socketPath)
	return os.IsNotExist(err)
}

func dialLocal(ctx context.Context, socketPath string, timeout time.Duration) (net.Conn, error) {
	d := net.Dialer{Timeout: timeout}
	return d.DialContext(ctx, "unix", socketPath)
}

func isStaleSocketPath(socketPath string, dialErr error) bool {
	if !errors.Is(dialErr, syscall.ECONNREFUSED) {
		return false
	}
	fi, err := os.Lstat(socketPath)
	if err != nil {
		return false
	}
	return fi.Mode()&os.ModeSocket != 0
}

func removeStaleSocketPath(socketPath string) error {
	fi, err := os.Lstat(socketPath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	if fi.Mode()&os.ModeSocket == 0 {
		return fmt.Errorf("refusing to remove non-socket path %s", socketPath)
	}
	return os.Remove(socketPath)
}
