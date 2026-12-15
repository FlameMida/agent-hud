//go:build windows

package sync

import (
	"os/exec"
	"syscall"
)

const (
	winCreateNewProcessGroup = 0x00000200
	winCreateNoWindow        = 0x08000000
)

func configureDetachedProc(cmd *exec.Cmd) {
	if cmd == nil {
		return
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CreationFlags: winCreateNoWindow | winCreateNewProcessGroup,
	}
}

func reapDetachedAsync(cmd *exec.Cmd) {
	if cmd == nil {
		return
	}
	go func() {
		_ = cmd.Wait()
	}()
}
