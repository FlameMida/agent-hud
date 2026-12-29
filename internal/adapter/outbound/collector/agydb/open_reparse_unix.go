//go:build !windows

package agydb

import (
	"os"
	"syscall"
)

func checkNotReparsePointInfo(_ os.FileInfo) error {
	return nil
}

func checkNotReparsePointFile(_ *os.File) error {
	return nil
}

func extractFileDevIno(fi os.FileInfo, _ *os.File) (dev uint64, ino uint64, stable bool) {
	if fi == nil {
		return 0, 0, false
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok || st == nil {
		return 0, 0, false
	}
	return uint64(st.Dev), uint64(st.Ino), st.Ino != 0
}
