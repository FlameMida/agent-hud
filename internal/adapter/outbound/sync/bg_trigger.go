package sync

import (
	"errors"
	"os"
	"os/exec"
	"regexp"
	"strings"

	"github.com/FlameMida/agent-hud/internal/port"
)

var reAllowedScopeToken = regexp.MustCompile(`^agy(-[0-9a-f]{12})?$`)

// BackgroundTrigger spawns detached one-shot `agent-hud sync` child processes without blocking render.
// Argv strictly passes single target ("quota" or "pricing", never "all"), --cwd, --host, optional
// CLI explicit --config, and opaque truncated scope token (never email, credentials, or full hash).
type BackgroundTrigger struct {
	binPath string
	env     map[string]string
}

// NewBackgroundTrigger creates a detached background sync trigger.
func NewBackgroundTrigger(binPath string, env map[string]string) *BackgroundTrigger {
	return &BackgroundTrigger{
		binPath: binPath,
		env:     env,
	}
}

// Trigger launches a detached one-shot `agent-hud sync` process and returns immediately.
func (t *BackgroundTrigger) Trigger(req port.BackgroundSyncRequest) error {
	if t == nil || strings.TrimSpace(t.binPath) == "" {
		return nil
	}
	target := strings.ToLower(strings.TrimSpace(req.Target))
	if target != "quota" && target != "pricing" {
		return errors.New("background sync requires explicit single target (quota or pricing)")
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

	cmd := exec.Command(t.binPath, args...)
	if len(t.env) > 0 {
		envList := make([]string, 0, len(t.env))
		for k, v := range t.env {
			envList = append(envList, k+"="+v)
		}
		cmd.Env = envList
	} else {
		cmd.Env = os.Environ()
	}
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

var _ port.BackgroundSyncTrigger = (*BackgroundTrigger)(nil)
