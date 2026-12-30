package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"

	"github.com/FlameMida/agent-hud/internal/domain/layout"
	"github.com/FlameMida/agent-hud/internal/port"
)

func (r *Runner) execPath(ctx context.Context, sub string, noModifyPath, asJSON, verbose bool, locale string, tr port.Translator, stdout, stderr io.Writer, env map[string]string) int {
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

	if tr == nil {
		tr = r.deps.Translator
	}
	if locale == "" {
		locale = resolveCLILocale(env, r.deps.ConfigStore, tr)
	}
	pres := newCLIPresenter(stdout, stderr, env, tr, locale, verbose)
	pres.RenderPath(rep, err)
	return exitCode
}
