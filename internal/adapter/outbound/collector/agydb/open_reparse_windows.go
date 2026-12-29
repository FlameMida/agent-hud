//go:build windows

package agydb

import (
	"errors"
	"os"
	"syscall"
)

var errWindowsReparsePoint = errors.New("agydb: refusing Windows reparse point")

func checkNotReparsePointInfo(fi os.FileInfo) error {
	if fi == nil {
		return nil
	}
	if data, ok := fi.Sys().(*syscall.Win32FileAttributeData); ok && data != nil {
		if data.FileAttributes&syscall.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
			return errWindowsReparsePoint
		}
	}
	return nil
}

func checkNotReparsePointFile(f *os.File) error {
	if f == nil {
		return nil
	}
	var info syscall.ByHandleFileInformation
	if err := syscall.GetFileInformationByHandle(syscall.Handle(f.Fd()), &info); err != nil {
		return err
	}
	if info.FileAttributes&syscall.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		return errWindowsReparsePoint
	}
	return nil
}

func extractFileDevIno(_ os.FileInfo, f *os.File) (dev uint64, ino uint64, stable bool) {
	if f == nil {
		return 0, 0, false
	}
	var info syscall.ByHandleFileInformation
	if err := syscall.GetFileInformationByHandle(syscall.Handle(f.Fd()), &info); err != nil {
		return 0, 0, false
	}
	idx := (uint64(info.FileIndexHigh) << 32) | uint64(info.FileIndexLow)
	return uint64(info.VolumeSerialNumber), idx, idx != 0
}
