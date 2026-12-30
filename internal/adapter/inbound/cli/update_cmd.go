package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"

	"github.com/FlameMida/agent-hud/internal/domain/layout"
	"github.com/FlameMida/agent-hud/internal/port"
)

type updateCmdParams struct {
	Check           bool
	Force           bool
	Background      bool
	PostApply       bool
	FromVersion     string
	ExpectedVersion string
	ExpectedSHA256  string
	Host            string
	Offline         bool
	ConfigPath      string
	ConfigExplicit  bool
	CWD             string
	CWDExplicit     bool
	AsJSON          bool
}

func (r *Runner) execUpdate(ctx context.Context, p updateCmdParams, stdout, stderr io.Writer, env map[string]string) int {
	emitErr := func(code, msg string, exitCode int) int {
		if p.AsJSON {
			writeJSONError(stdout, code, msg)
		} else if stderr != nil {
			_, _ = fmt.Fprintln(stderr, layout.RedactText(msg))
		}
		return exitCode
	}

	cwd := p.CWD
	if !p.CWDExplicit {
		if wd, err := os.Getwd(); err == nil {
			cwd = wd
		}
	}

	if r.deps.Update == nil {
		return emitErr("unavailable", "update service unavailable", 1)
	}

	rep, exitCode, err := r.deps.Update.Update(ctx, port.UpdateRequest{
		Check:               p.Check,
		Force:               p.Force,
		Background:          p.Background,
		PostApply:           p.PostApply,
		FromVersion:         p.FromVersion,
		ExpectedVersion:     p.ExpectedVersion,
		ExpectedSHA256:      p.ExpectedSHA256,
		HostID:              p.Host,
		Offline:             p.Offline,
		ConfigPath:          p.ConfigPath,
		IsCLIExplicitConfig: p.ConfigExplicit,
		CWD:                 cwd,
		Env:                 env,
	})

	if exitCode == 2 {
		msg := rep.Error
		if msg == "" && err != nil {
			msg = err.Error()
		}
		return emitErr("invalid_args", msg, 2)
	}

	if p.AsJSON {
		enc, _ := json.MarshalIndent(rep, "", "  ")
		if stdout != nil {
			_, _ = fmt.Fprintln(stdout, string(enc))
		}
		return exitCode
	}

	if stdout != nil {
		_, _ = fmt.Fprintf(stdout, "update: action=%s current=%s", rep.Action, rep.CurrentVersion)
		if rep.LatestVersion != "" {
			_, _ = fmt.Fprintf(stdout, " latest=%s", rep.LatestVersion)
		}
		if rep.Reason != "" {
			_, _ = fmt.Fprintf(stdout, " reason=%s", rep.Reason)
		}
		_, _ = fmt.Fprintln(stdout)
		for _, a := range rep.PostApplyActions {
			_, _ = fmt.Fprintf(stdout, "  %s: %s", a.ID, a.Status)
			if a.Message != "" {
				_, _ = fmt.Fprintf(stdout, " (%s)", a.Message)
			}
			_, _ = fmt.Fprintln(stdout)
		}
	}
	if err != nil && stderr != nil && rep.Error != "" {
		_, _ = fmt.Fprintln(stderr, rep.Error)
	}
	return exitCode
}
