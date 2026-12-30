//go:build windows

package main

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

func detectOSLocale() string {
	proc := windows.NewLazySystemDLL("kernel32.dll").NewProc("GetUserDefaultLocaleName")
	if proc.Find() != nil {
		return ""
	}
	buf := make([]uint16, 85) // LOCALE_NAME_MAX_LENGTH
	n, _, _ := proc.Call(uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	if n <= 1 || int(n) > len(buf) {
		return ""
	}
	return windows.UTF16ToString(buf[:n-1])
}
