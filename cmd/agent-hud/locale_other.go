//go:build !darwin && !windows

package main

func detectOSLocale() string {
	return ""
}
