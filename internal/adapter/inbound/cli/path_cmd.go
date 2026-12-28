package cli

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"

	"github.com/FlameMida/agent-hud/internal/domain/layout"
	"github.com/FlameMida/agent-hud/internal/port"
)

func (r *Runner) runPath(ctx context.Context, args []string, stdout, stderr io.Writer, env map[string]string) int {
	wantJSON := hasJSONFlag(args)
	emitErr := func(code, msg string, exitCode int) int {
		if wantJSON {
			writeJSONError(stdout, code, msg)
		} else if stderr != nil {
			_, _ = fmt.Fprintln(stderr, layout.RedactText(msg))
		}
		return exitCode
	}

	if len(args) == 0 {
		return emitErr("invalid_args", "usage: agent-hud path <status|install|uninstall> [--no-modify-path] [--json]", 2)
	}
	sub := args[0]
	switch sub {
	case "status", "install", "uninstall":
	default:
		return emitErr("invalid_args", fmt.Sprintf("unknown path action %q (expected status, install, or uninstall)", sub), 2)
	}

	fs := flag.NewFlagSet("path "+sub, flag.ContinueOnError)
	if wantJSON {
		fs.SetOutput(io.Discard)
	} else if stderr != nil {
		fs.SetOutput(stderr)
	}
	noModifyPath := fs.Bool("no-modify-path", false, "skip modifying symlink, shell rc files, or Windows PATH")
	asJSON := fs.Bool("json", false, "output structured JSON")

	if err := fs.Parse(args[1:]); err != nil {
		return emitErr("invalid_args", err.Error(), 2)
	}
	if fs.NArg() > 0 {
		return emitErr("invalid_args", fmt.Sprintf("unexpected arguments: %v", fs.Args()), 2)
	}
	if *noModifyPath && sub != "install" {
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
		rep, exitCode, err = r.deps.Path.Install(ctx, env, port.PathInstallOptions{NoModifyPath: *noModifyPath})
	case "uninstall":
		rep, exitCode, err = r.deps.Path.Uninstall(ctx, env)
	}

	if *asJSON || wantJSON {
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
