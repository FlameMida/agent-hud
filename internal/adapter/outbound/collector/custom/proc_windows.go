//go:build windows

package custom

import (
	"os/exec"
	"time"
)

func configureProcessGroup(cmd *exec.Cmd) {
	cmd.WaitDelay = 50 * time.Millisecond
}
