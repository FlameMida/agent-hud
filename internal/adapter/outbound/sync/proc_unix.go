//go:build unix

package sync

import (
	"os/exec"
	"syscall"
)

func configureDetachedProc(cmd *exec.Cmd) {
	if cmd == nil {
		return
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Setsid: true,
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
