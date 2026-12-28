package cli

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/FlameMida/agent-hud/internal/domain/layout"
	"github.com/FlameMida/agent-hud/internal/port"
)

func (r *Runner) runUpdate(ctx context.Context, args []string, stdout, stderr io.Writer, env map[string]string) int {
	wantJSON := hasJSONFlag(args)
	emitErr := func(code, msg string, exitCode int) int {
		if wantJSON {
			writeJSONError(stdout, code, msg)
		} else if stderr != nil {
			_, _ = fmt.Fprintln(stderr, layout.RedactText(msg))
		}
		return exitCode
	}

	fs := flag.NewFlagSet("update", flag.ContinueOnError)
	if wantJSON {
		fs.SetOutput(io.Discard)
	} else if stderr != nil {
		fs.SetOutput(stderr)
	}

	check := fs.Bool("check", false, "check latest release version without downloading or modifying binary")
	force := fs.Bool("force", false, "force update even when update.mode is off")
	background := fs.Bool("background", false, "run in silent background mode respecting cooldown and update.mode")
	postApply := fs.Bool("post-apply", false, "internal stage-3 reconciliation invoked by newly installed binary")
	fromVersion := fs.String("from-version", "", "previous version before update (requires --post-apply)")
	expectedVersion := fs.String("expected-version", "", "expected target SemVer version (required with --post-apply)")
	expectedSHA256 := fs.String("expected-sha256", "", "expected 64-hex SHA-256 of stable binary (required with --post-apply)")
	host := fs.String("host", "", "host identifier for hostOverrides network policy (claude|agy|pi|codex)")
	offline := fs.Bool("offline", false, "disable all outbound network requests")
	cfgPath := fs.String("config", "", "explicit configuration file path")
	cwdFlag := fs.String("cwd", "", "workspace directory for project config policy")
	asJSON := fs.Bool("json", false, "output structured JSON")

	if err := fs.Parse(args); err != nil {
		return emitErr("invalid_args", err.Error(), 2)
	}
	if fs.NArg() > 0 {
		return emitErr("invalid_args", fmt.Sprintf("unexpected arguments: %v", fs.Args()), 2)
	}

	cwdExplicit := false
	cfgExplicit := false
	fs.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "cwd":
			cwdExplicit = true
		case "config":
			cfgExplicit = true
		}
	})

	cwd := *cwdFlag
	if !cwdExplicit {
		if wd, err := os.Getwd(); err == nil {
			cwd = wd
		}
	}

	if r.deps.Update == nil {
		return emitErr("unavailable", "update service unavailable", 1)
	}

	rep, exitCode, err := r.deps.Update.Update(ctx, port.UpdateRequest{
		Check:               *check,
		Force:               *force,
		Background:          *background,
		PostApply:           *postApply,
		FromVersion:         *fromVersion,
		ExpectedVersion:     *expectedVersion,
		ExpectedSHA256:      *expectedSHA256,
		HostID:              *host,
		Offline:             *offline,
		ConfigPath:          *cfgPath,
		IsCLIExplicitConfig: cfgExplicit,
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

	if *asJSON || wantJSON {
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
