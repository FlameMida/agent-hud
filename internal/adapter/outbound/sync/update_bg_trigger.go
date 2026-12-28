package sync

import (
	"os/exec"
	"strings"

	"github.com/FlameMida/agent-hud/internal/port"
)

// BackgroundUpdateTrigger spawns detached one-shot `agent-hud update --background` child processes
// after verifying the startup-captured TrustedExecutableIdentity (Lstat + SameFile + SHA-256).
type BackgroundUpdateTrigger struct {
	identity   *TrustedExecutableIdentity
	disabled   bool
	captureErr error
	env        map[string]string
}

// NewBackgroundUpdateTrigger creates a detached background update trigger bound to trustedExePath.
// Passing an empty path silently disables background update spawning (e.g. under go test).
func NewBackgroundUpdateTrigger(trustedExePath string, env map[string]string) *BackgroundUpdateTrigger {
	if strings.TrimSpace(trustedExePath) == "" {
		return &BackgroundUpdateTrigger{
			disabled: true,
			env:      env,
		}
	}
	id, err := CaptureTrustedExecutable(trustedExePath)
	return &BackgroundUpdateTrigger{
		identity:   id,
		captureErr: err,
		env:        env,
	}
}

// TriggerUpdate verifies executable identity/SHA-256 and launches a detached `update --background` child.
func (t *BackgroundUpdateTrigger) TriggerUpdate(req port.BackgroundUpdateRequest) error {
	if t == nil || t.disabled {
		return nil
	}
	if t.captureErr != nil {
		return t.captureErr
	}
	if t.identity == nil {
		return ErrUntrustedExecutable
	}
	if err := t.identity.VerifyBeforeExec(); err != nil {
		return err
	}

	args := []string{"update", "--background"}
	if host := strings.TrimSpace(req.HostID); host != "" {
		args = append(args, "--host", host)
	}
	if req.NoWorkspace {
		args = append(args, "--cwd=")
	} else if strings.TrimSpace(req.CWD) != "" {
		// Preserve raw non-empty CWD verbatim including legal trailing spaces.
		args = append(args, "--cwd", req.CWD)
	}
	if req.IsCLIExplicitConfig && strings.TrimSpace(req.ConfigPath) != "" {
		args = append(args, "--config", strings.TrimSpace(req.ConfigPath))
	}

	cmd := exec.Command(t.identity.AbsPath(), args...)
	cmd.Env = buildChildEnv(t.env)
	cmd.Stdin = nil
	cmd.Stdout = nil
	cmd.Stderr = nil
	configureDetachedProc(cmd)

	if err := cmd.Start(); err != nil {
		return err
	}
	reapDetachedAsync(cmd)
	return nil
}

// Disabled reports whether background update spawning is intentionally disabled (empty exe path).
func (t *BackgroundUpdateTrigger) Disabled() bool {
	return t == nil || t.disabled
}

var _ port.BackgroundUpdateTrigger = (*BackgroundUpdateTrigger)(nil)
