package paths

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

type sentinelErrReader struct {
	r          io.Reader
	afterBytes int64
	readSoFar  int64
	err        error
}

func (s *sentinelErrReader) Read(p []byte) (int, error) {
	if s.readSoFar >= s.afterBytes {
		return 0, s.err
	}
	rem := s.afterBytes - s.readSoFar
	if int64(len(p)) > rem {
		p = p[:rem]
	}
	n, err := s.r.Read(p)
	s.readSoFar += int64(n)
	return n, err
}

func TestReadBoundedRegularFileMatrixAndRoot(t *testing.T) {
	dir := t.TempDir()

	// 1. Empty file with MaxBytes == 0 is valid and returns empty slice.
	emptyPath := filepath.Join(dir, "empty.txt")
	if err := os.WriteFile(emptyPath, nil, 0o600); err != nil {
		t.Fatalf("write empty: %v", err)
	}
	for _, strict := range []bool{false, true} {
		got, err := ReadBoundedRegularFile(emptyPath, BoundedReadOptions{
			MaxBytes:       0,
			StrictSnapshot: strict,
		})
		if err != nil {
			t.Fatalf("empty MaxBytes=0 strict=%v: unexpected err=%v", strict, err)
		}
		if len(got) != 0 {
			t.Fatalf("empty MaxBytes=0 strict=%v: got len=%d, want 0", strict, len(got))
		}
	}

	// 2. Exact MaxBytes succeeds in both strict and non-strict modes.
	exactData := []byte("0123456789")
	exactPath := filepath.Join(dir, "exact.txt")
	if err := os.WriteFile(exactPath, exactData, 0o600); err != nil {
		t.Fatalf("write exact: %v", err)
	}
	for _, strict := range []bool{false, true} {
		got, err := ReadBoundedRegularFile(exactPath, BoundedReadOptions{
			MaxBytes:       int64(len(exactData)),
			StrictSnapshot: strict,
		})
		if err != nil {
			t.Fatalf("exact strict=%v: unexpected err=%v", strict, err)
		}
		if !bytes.Equal(got, exactData) {
			t.Fatalf("exact strict=%v: got %q, want %q", strict, got, exactData)
		}
	}

	// 3. MaxBytes + 1 returns nil, ErrFileTooLarge.
	overData := append(append([]byte(nil), exactData...), 'x')
	overPath := filepath.Join(dir, "over.txt")
	if err := os.WriteFile(overPath, overData, 0o600); err != nil {
		t.Fatalf("write over: %v", err)
	}
	for _, strict := range []bool{false, true} {
		got, err := ReadBoundedRegularFile(overPath, BoundedReadOptions{
			MaxBytes:       int64(len(exactData)),
			StrictSnapshot: strict,
		})
		if !errors.Is(err, ErrFileTooLarge) {
			t.Fatalf("over strict=%v: err=%v, want ErrFileTooLarge", strict, err)
		}
		if got != nil {
			t.Fatalf("over strict=%v: expected nil bytes on ErrFileTooLarge, got len=%d", strict, len(got))
		}
	}

	// 4. Directory returns ErrNotRegularFile.
	subDir := filepath.Join(dir, "subdir")
	if err := os.Mkdir(subDir, 0o700); err != nil {
		t.Fatalf("mkdir subdir: %v", err)
	}
	for _, rejectSymlink := range []bool{false, true} {
		if got, err := ReadBoundedRegularFile(subDir, BoundedReadOptions{
			MaxBytes:      1024,
			RejectSymlink: rejectSymlink,
		}); !errors.Is(err, ErrNotRegularFile) || got != nil {
			t.Fatalf("dir rejectSymlink=%v: got=(%v, %v), want (nil, ErrNotRegularFile)", rejectSymlink, got, err)
		}
	}

	// 5. Symlink: RejectSymlink=true returns ErrSymlinkRejected; false allows valid symlink to regular file.
	symPath := filepath.Join(dir, "link.txt")
	if err := os.Symlink(exactPath, symPath); err != nil {
		if runtime.GOOS == "windows" {
			t.Logf("skipping symlink assertions on unprivileged Windows: %v", err)
		} else {
			t.Fatalf("symlink: %v", err)
		}
	} else {
		if got, err := ReadBoundedRegularFile(symPath, BoundedReadOptions{
			MaxBytes:      1024,
			RejectSymlink: true,
		}); !errors.Is(err, ErrSymlinkRejected) || got != nil {
			t.Fatalf("symlink RejectSymlink=true: got=(%v, %v), want (nil, ErrSymlinkRejected)", got, err)
		}
		if got, err := ReadBoundedRegularFile(symPath, BoundedReadOptions{
			MaxBytes:      1024,
			RejectSymlink: false,
		}); err != nil || !bytes.Equal(got, exactData) {
			t.Fatalf("symlink RejectSymlink=false: got=(%q, %v), want (%q, nil)", got, err, exactData)
		}
	}

	// 6. Missing file returns os.ErrNotExist.
	missingPath := filepath.Join(dir, "missing.txt")
	for _, rejectSymlink := range []bool{false, true} {
		if _, err := ReadBoundedRegularFile(missingPath, BoundedReadOptions{
			MaxBytes:      1024,
			RejectSymlink: rejectSymlink,
		}); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("missing rejectSymlink=%v: err=%v, want os.ErrNotExist", rejectSymlink, err)
		}
	}

	// 7. ReadBoundedRegularFileInRoot mirrors all behaviors.
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatalf("OpenRoot: %v", err)
	}
	defer func() { _ = root.Close() }()

	relLink := filepath.Join(dir, "rel-link.txt")
	relLinkOK := true
	if err := os.Symlink("exact.txt", relLink); err != nil {
		if runtime.GOOS == "windows" {
			relLinkOK = false
			t.Logf("skipping root symlink assertions on unprivileged Windows: %v", err)
		} else {
			t.Fatalf("rel symlink: %v", err)
		}
	}

	if got, err := ReadBoundedRegularFileInRoot(root, "empty.txt", BoundedReadOptions{MaxBytes: 0, StrictSnapshot: true, RejectSymlink: true}); err != nil || len(got) != 0 {
		t.Fatalf("root empty: got=(%v, %v)", got, err)
	}
	if got, err := ReadBoundedRegularFileInRoot(root, "exact.txt", BoundedReadOptions{MaxBytes: int64(len(exactData)), StrictSnapshot: true, RejectSymlink: true}); err != nil || !bytes.Equal(got, exactData) {
		t.Fatalf("root exact: got=(%q, %v)", got, err)
	}
	if got, err := ReadBoundedRegularFileInRoot(root, "over.txt", BoundedReadOptions{MaxBytes: int64(len(exactData)), StrictSnapshot: true, RejectSymlink: true}); !errors.Is(err, ErrFileTooLarge) || got != nil {
		t.Fatalf("root over: got=(%v, %v), want ErrFileTooLarge", got, err)
	}
	if got, err := ReadBoundedRegularFileInRoot(root, "subdir", BoundedReadOptions{MaxBytes: 1024, StrictSnapshot: true, RejectSymlink: true}); !errors.Is(err, ErrNotRegularFile) || got != nil {
		t.Fatalf("root subdir: got=(%v, %v), want ErrNotRegularFile", got, err)
	}
	if relLinkOK {
		if got, err := ReadBoundedRegularFileInRoot(root, "rel-link.txt", BoundedReadOptions{MaxBytes: 1024, StrictSnapshot: true, RejectSymlink: true}); !errors.Is(err, ErrSymlinkRejected) || got != nil {
			t.Fatalf("root symlink reject: got=(%v, %v), want ErrSymlinkRejected", got, err)
		}
		if got, err := ReadBoundedRegularFileInRoot(root, "rel-link.txt", BoundedReadOptions{MaxBytes: 1024, StrictSnapshot: true, RejectSymlink: false}); err != nil || !bytes.Equal(got, exactData) {
			t.Fatalf("root symlink allow: got=(%q, %v)", got, err)
		}
	}
	if _, err := ReadBoundedRegularFileInRoot(root, "missing.txt", BoundedReadOptions{MaxBytes: 1024, StrictSnapshot: true, RejectSymlink: true}); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("root missing: err=%v, want os.ErrNotExist", err)
	}

	// 8. Hook-driven mid-read races and sentinel non-EOF error.
	t.Run("hook_short_read_shrink", func(t *testing.T) {
		p := filepath.Join(t.TempDir(), "shrink.txt")
		if err := os.WriteFile(p, []byte("abcdefghij"), 0o600); err != nil {
			t.Fatal(err)
		}
		restore := setBoundedReadTestHooks(boundedReadHooks{
			afterStat: func(path string) {
				_ = os.Truncate(path, 3)
			},
		})
		defer restore()

		got, err := ReadBoundedRegularFile(p, BoundedReadOptions{MaxBytes: 64, StrictSnapshot: true})
		if !errors.Is(err, ErrFileChangedDuringRead) || got != nil {
			t.Fatalf("short read: got=(%v, %v), want (nil, ErrFileChangedDuringRead)", got, err)
		}
	})

	t.Run("hook_grow_across_max_from_smaller_initial_size", func(t *testing.T) {
		p := filepath.Join(t.TempDir(), "grow-over.txt")
		if err := os.WriteFile(p, []byte("abcd"), 0o600); err != nil {
			t.Fatal(err)
		}
		restore := setBoundedReadTestHooks(boundedReadHooks{
			afterReadFull: func(path string) {
				f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0o600)
				if err == nil {
					_, _ = f.WriteString("0123456789")
					_ = f.Close()
				}
			},
		})
		defer restore()

		got, err := ReadBoundedRegularFile(p, BoundedReadOptions{MaxBytes: 10, StrictSnapshot: true})
		if !errors.Is(err, ErrFileTooLarge) || got != nil {
			t.Fatalf("grow across max: got=(%v, %v), want (nil, ErrFileTooLarge)", got, err)
		}
	})

	t.Run("hook_grow_within_max", func(t *testing.T) {
		p := filepath.Join(t.TempDir(), "grow-within.txt")
		if err := os.WriteFile(p, []byte("abcd"), 0o600); err != nil {
			t.Fatal(err)
		}
		restore := setBoundedReadTestHooks(boundedReadHooks{
			afterReadFull: func(path string) {
				f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0o600)
				if err == nil {
					_, _ = f.WriteString("ef")
					_ = f.Close()
				}
			},
		})
		defer restore()

		got, err := ReadBoundedRegularFile(p, BoundedReadOptions{MaxBytes: 10, StrictSnapshot: true})
		if !errors.Is(err, ErrFileChangedDuringRead) || got != nil {
			t.Fatalf("grow within max: got=(%v, %v), want (nil, ErrFileChangedDuringRead)", got, err)
		}
	})

	t.Run("hook_sentinel_non_eof_error", func(t *testing.T) {
		p := filepath.Join(t.TempDir(), "sentinel-err.txt")
		if err := os.WriteFile(p, []byte("abcd"), 0o600); err != nil {
			t.Fatal(err)
		}
		injected := errors.New("simulated EIO on sentinel read")
		restore := setBoundedReadTestHooks(boundedReadHooks{
			wrapReader: func(_ string, r io.Reader) io.Reader {
				return &sentinelErrReader{r: r, afterBytes: 4, err: injected}
			},
		})
		defer restore()

		got, err := ReadBoundedRegularFile(p, BoundedReadOptions{MaxBytes: 10, StrictSnapshot: true})
		if !errors.Is(err, injected) || got != nil {
			t.Fatalf("sentinel non-EOF err: got=(%v, %v), want (nil, injected)", got, err)
		}
	})
}
