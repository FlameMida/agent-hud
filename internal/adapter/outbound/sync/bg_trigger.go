package sync

import (
	"errors"
	"os/exec"
	"regexp"
	"strings"

	"github.com/FlameMida/agent-hud/internal/port"
)

var reAllowedScopeToken = regexp.MustCompile(`^agy(-[0-9a-f]{12})?$`)

// BackgroundTrigger spawns detached one-shot `agent-hud sync` child processes without blocking render.
// It binds startup TrustedExecutableIdentity (Lstat + SameFile + SHA-256) and re-verifies before exec.
// Argv strictly passes single target ("quota" or "pricing", never "all"), --cwd, --host, optional
// CLI explicit --config, and opaque truncated scope token (never email, credentials, or full hash).
type BackgroundTrigger struct {
	identity   *TrustedExecutableIdentity
	disabled   bool
	captureErr error
	env        map[string]string
}

// NewBackgroundTrigger creates a detached background sync trigger bound to binPath.
// Passing an empty path silently disables background sync spawning (e.g. under go test).
func NewBackgroundTrigger(binPath string, env map[string]string) *BackgroundTrigger {
	if strings.TrimSpace(binPath) == "" {
		return &BackgroundTrigger{
			disabled: true,
			env:      env,
		}
	}
	id, err := CaptureTrustedExecutable(binPath)
	return &BackgroundTrigger{
		identity:   id,
		captureErr: err,
		env:        env,
	}
}

// Trigger verifies executable identity/SHA-256 and launches a detached one-shot `agent-hud sync` process.
func (t *BackgroundTrigger) Trigger(req port.BackgroundSyncRequest) error {
	if t == nil || t.disabled {
		return nil
	}
	if t.captureErr != nil {
		return t.captureErr
	}
	if t.identity == nil {
		return ErrUntrustedExecutable
	}
	target := strings.ToLower(strings.TrimSpace(req.Target))
	if target != "quota" && target != "pricing" {
		return errors.New("background sync requires explicit single target (quota or pricing)")
	}
	if err := t.identity.VerifyBeforeExec(); err != nil {
		return err
	}

	args := []string{"sync", "--target", target, "--background"}
	if target == "quota" && req.Scope != "" {
		scope := strings.ToLower(strings.TrimSpace(req.Scope))
		if reAllowedScopeToken.MatchString(scope) {
			args = append(args, "--scope", scope)
		}
	}
	if req.NoWorkspace {
		args = append(args, "--cwd=")
	} else if strings.TrimSpace(req.CWD) != "" {
		// Preserve raw non-empty CWD verbatim including legal trailing spaces.
		args = append(args, "--cwd", req.CWD)
	}
	if host := strings.TrimSpace(req.HostID); host != "" {
		args = append(args, "--host", host)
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

// Disabled reports whether background sync spawning is intentionally disabled (empty exe path).
func (t *BackgroundTrigger) Disabled() bool {
	return t == nil || t.disabled
}

var _ port.BackgroundSyncTrigger = (*BackgroundTrigger)(nil)
