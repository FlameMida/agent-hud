package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"

	"github.com/FlameMida/agent-hud/internal/domain/layout"
	"github.com/FlameMida/agent-hud/internal/port"
)

func (r *Runner) execPath(ctx context.Context, sub string, noModifyPath, asJSON bool, stdout, stderr io.Writer, env map[string]string) int {
	emitErr := func(code, msg string, exitCode int) int {
		if asJSON {
			writeJSONError(stdout, code, msg)
		} else if stderr != nil {
			_, _ = fmt.Fprintln(stderr, layout.RedactText(msg))
		}
		return exitCode
	}

	if noModifyPath && sub != "install" {
		return emitErr("invalid_args", "--no-modify-path is only valid with 'agent-hud path install'", 2)
	}
	if r.deps.Path == nil {
		return emitErr("unavailable", "path service unavailable", 1)
	}

	var (
		rep      port.PathConfigReport
		exitCode int
		err      error
	)
	switch sub {
	case "status":
		rep, err = r.deps.Path.Status(ctx, env)
		if err != nil {
			exitCode = 1
		}
	case "install":
		rep, exitCode, err = r.deps.Path.Install(ctx, env, port.PathInstallOptions{NoModifyPath: noModifyPath})
	case "uninstall":
		rep, exitCode, err = r.deps.Path.Uninstall(ctx, env)
	}

	if asJSON {
		enc, _ := json.MarshalIndent(rep, "", "  ")
		if stdout != nil {
			_, _ = fmt.Fprintln(stdout, string(enc))
		}
		return exitCode
	}

	if stdout != nil {
		_, _ = fmt.Fprintf(stdout, "path %s: action=%s ok=%v", rep.Operation, rep.Action, rep.OK)
		if rep.Reason != "" {
			_, _ = fmt.Fprintf(stdout, " reason=%s", rep.Reason)
		}
		_, _ = fmt.Fprintln(stdout)
		if rep.PathGuidance != "" {
			_, _ = fmt.Fprintf(stdout, "  guidance: %s\n", rep.PathGuidance)
		}
		for _, f := range rep.ManualFollowups {
			_, _ = fmt.Fprintf(stdout, "  note: %s\n", f)
		}
	}
	if err != nil && stderr != nil && rep.Error != "" {
		_, _ = fmt.Fprintln(stderr, rep.Error)
	}
	return exitCode
}
