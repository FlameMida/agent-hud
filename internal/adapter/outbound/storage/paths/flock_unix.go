//go:build unix

package paths

import (
	"errors"
	"os"
	"path/filepath"
	"sync"
	"syscall"
)

// TryAcquireFileLock attempts a non-blocking OS-kernel exclusive lock on lockPath via flock(2).
// If another process or descriptor holds the lock, it returns (nil, false, nil) immediately.
// The lock file itself is intentionally never unlinked on release to avoid inode-split races,
// and *.flock files are permanently excluded from SweepOrphans.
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
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) || errors.Is(err, syscall.EAGAIN) {
			return nil, false, nil
		}
		return nil, false, err
	}

	var once sync.Once
	return func() {
		once.Do(func() {
			_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
			_ = f.Close()
		})
	}, true, nil
}

// TryAcquireSharedLock attempts a non-blocking OS-kernel shared lock on lockPath via flock(2).
// Multiple shared holders coexist concurrently while mutually excluding TryAcquireFileLock (LOCK_EX).
// The lock file is intentionally never unlinked on release.
func TryAcquireSharedLock(lockPath string) (unlock func(), acquired bool, err error) {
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
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_SH|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) || errors.Is(err, syscall.EAGAIN) {
			return nil, false, nil
		}
		return nil, false, err
	}

	var once sync.Once
	return func() {
		once.Do(func() {
			_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
			_ = f.Close()
		})
	}, true, nil
}
