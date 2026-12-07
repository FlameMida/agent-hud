//go:build !windows

package git

import (
	"os/exec"
	"syscall"
	"time"
)

func configureProcessGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.WaitDelay = 50 * time.Millisecond
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		// Kill entire process group so child processes (e.g. sleep/hooks) cannot linger.
		return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
}
