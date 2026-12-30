package paths

import (
	"errors"
	"fmt"
	"io"
	"os"
	"sync"
)

const (
	// MaxConfigFileBytes is the symmetric 4 MiB ceiling for JSONC configs, pricing catalog,
	// host settings/hooks/package.json, workspace read-only configs, host backups, and
	// non-SKILL.md managed Pi package assets.
	MaxConfigFileBytes int64 = 4 << 20
	// MaxLocaleFileBytes is the 2 MiB ceiling for external custom i18n locale packs.
	MaxLocaleFileBytes int64 = 2 << 20
	// MaxStateFileBytes is the symmetric 1 MiB ceiling for sync/update/quota states,
	// wire-state records, managed SKILL.md, Pi .manifest.json, uninstall journals,
	// and daemon shutdown receipts.
	MaxStateFileBytes int64 = 1 << 20
)

var (
	// ErrFileTooLarge indicates a file exceeds its configured byte limit on read or write.
	ErrFileTooLarge = errors.New("file exceeds maximum allowed size")
	// ErrNotRegularFile indicates the target path is not a regular file (e.g. directory, pipe, device).
	ErrNotRegularFile = errors.New("path is not a regular file")
	// ErrFileChangedDuringRead indicates the file shrunk or grew mid-read under StrictSnapshot.
	ErrFileChangedDuringRead = errors.New("file changed during read")
	// ErrSymlinkRejected indicates a symbolic link was encountered when RejectSymlink is enabled.
	ErrSymlinkRejected = errors.New("symlink rejected")
)

// BoundedReadOptions configures size bounds, snapshot strictness, and symlink handling.
type BoundedReadOptions struct {
	MaxBytes       int64
	StrictSnapshot bool
	RejectSymlink  bool
}

type boundedReadHooks struct {
	afterStat     func(path string)
	afterReadFull func(path string)
	wrapReader    func(path string, r io.Reader) io.Reader
}

var (
	boundedReadHooksMu sync.RWMutex
	activeBoundedHooks boundedReadHooks
)

func getBoundedReadTestHooks() boundedReadHooks {
	boundedReadHooksMu.RLock()
	h := activeBoundedHooks
	boundedReadHooksMu.RUnlock()
	return h
}

func setBoundedReadTestHooks(h boundedReadHooks) func() {
	boundedReadHooksMu.Lock()
	prev := activeBoundedHooks
	activeBoundedHooks = h
	boundedReadHooksMu.Unlock()
	return func() {
		boundedReadHooksMu.Lock()
		activeBoundedHooks = prev
		boundedReadHooksMu.Unlock()
	}
}

// ReadBoundedRegularFile opens path, enforces regular-file and MaxBytes constraints without
// returning truncated prefixes to parsers, and optionally verifies snapshot stability and rejects symlinks.
func ReadBoundedRegularFile(path string, opts BoundedReadOptions) ([]byte, error) {
	if opts.MaxBytes < 0 {
		return nil, fmt.Errorf("%w: invalid max bytes %d", ErrFileTooLarge, opts.MaxBytes)
	}
	if opts.RejectSymlink {
		lfi, err := os.Lstat(path)
		if err != nil {
			return nil, err
		}
		if lfi.Mode()&os.ModeSymlink != 0 {
			return nil, fmt.Errorf("%w: %s", ErrSymlinkRejected, path)
		}
		if !lfi.Mode().IsRegular() {
			return nil, fmt.Errorf("%w: %s", ErrNotRegularFile, path)
		}
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	return readBoundedOpenedFile(f, path, opts)
}

// ReadBoundedRegularFileInRoot performs the same bounded regular-file read anchored to an os.Root.
func ReadBoundedRegularFileInRoot(root *os.Root, rel string, opts BoundedReadOptions) ([]byte, error) {
	if root == nil {
		return nil, errors.New("nil os.Root")
	}
	if opts.MaxBytes < 0 {
		return nil, fmt.Errorf("%w: invalid max bytes %d", ErrFileTooLarge, opts.MaxBytes)
	}
	if opts.RejectSymlink {
		lfi, err := root.Lstat(rel)
		if err != nil {
			return nil, err
		}
		if lfi.Mode()&os.ModeSymlink != 0 {
			return nil, fmt.Errorf("%w: %s", ErrSymlinkRejected, rel)
		}
		if !lfi.Mode().IsRegular() {
			return nil, fmt.Errorf("%w: %s", ErrNotRegularFile, rel)
		}
	}
	f, err := root.Open(rel)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	return readBoundedOpenedFile(f, rel, opts)
}

func readBoundedOpenedFile(f *os.File, label string, opts BoundedReadOptions) ([]byte, error) {
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%w: %s", ErrNotRegularFile, label)
	}
	sz := info.Size()
	if sz < 0 {
		return nil, fmt.Errorf("%w: %s (negative size %d)", ErrNotRegularFile, label, sz)
	}
	if sz > opts.MaxBytes {
		return nil, fmt.Errorf("%w: %s (%d > %d)", ErrFileTooLarge, label, sz, opts.MaxBytes)
	}

	hooks := getBoundedReadTestHooks()
	if hooks.afterStat != nil {
		hooks.afterStat(label)
	}

	var r io.Reader = f
	if hooks.wrapReader != nil {
		r = hooks.wrapReader(label, r)
	}

	if !opts.StrictSnapshot {
		data, rErr := io.ReadAll(io.LimitReader(r, opts.MaxBytes+1))
		if rErr != nil {
			return nil, rErr
		}
		if int64(len(data)) > opts.MaxBytes {
			return nil, fmt.Errorf("%w: %s (> %d)", ErrFileTooLarge, label, opts.MaxBytes)
		}
		if data == nil {
			return []byte{}, nil
		}
		return data, nil
	}

	buf := make([]byte, sz)
	if sz > 0 {
		n, rErr := io.ReadFull(r, buf)
		if rErr != nil {
			if errors.Is(rErr, io.EOF) || errors.Is(rErr, io.ErrUnexpectedEOF) {
				return nil, fmt.Errorf("%w: %s (short read %d < %d)", ErrFileChangedDuringRead, label, n, sz)
			}
			return nil, rErr
		}
	}

	if hooks.afterReadFull != nil {
		hooks.afterReadFull(label)
	}

	var sentinel [1]byte
	sn, sErr := io.ReadFull(r, sentinel[:])
	if sn > 0 {
		if sz+int64(sn) > opts.MaxBytes {
			return nil, fmt.Errorf("%w: %s (grew past %d during read)", ErrFileTooLarge, label, opts.MaxBytes)
		}
		remLimit := opts.MaxBytes - sz
		extra, dErr := io.Copy(io.Discard, io.LimitReader(r, remLimit))
		if sz+int64(sn)+extra > opts.MaxBytes {
			return nil, fmt.Errorf("%w: %s (grew past %d during read)", ErrFileTooLarge, label, opts.MaxBytes)
		}
		if dErr != nil {
			return nil, dErr
		}
		return nil, fmt.Errorf("%w: %s (grew during read)", ErrFileChangedDuringRead, label)
	}
	if sErr != nil && !errors.Is(sErr, io.EOF) {
		return nil, sErr
	}
	return buf, nil
}
