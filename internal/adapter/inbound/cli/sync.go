package cli

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"strings"

	"github.com/FlameMida/agent-hud/internal/domain/layout"
	"github.com/FlameMida/agent-hud/internal/port"
)

func hasJSONFlag(args []string) bool {
	for _, a := range args {
		if a == "--json" || a == "-json" || a == "--json=true" || a == "-json=true" {
			return true
		}
	}
	return false
}

func writeSyncJSONError(stdout io.Writer, code, msg string) {
	if stdout == nil {
		return
	}
	payload := map[string]any{
		"ok":        false,
		"errorCode": code,
		"error":     layout.RedactText(msg),
	}
	enc, _ := json.Marshal(payload)
	_, _ = fmt.Fprintln(stdout, string(enc))
}

func redactSyncReport(rep port.SyncReport) port.SyncReport {
	rep.Pricing.Source = layout.RedactText(rep.Pricing.Source)
	rep.Pricing.Reason = layout.RedactText(rep.Pricing.Reason)
	rep.Pricing.Error = layout.RedactText(rep.Pricing.Error)
	rep.Quota.ScopeLabel = layout.RedactText(rep.Quota.ScopeLabel)
	rep.Quota.Reason = layout.RedactText(rep.Quota.Reason)
	rep.Quota.Error = layout.RedactText(rep.Quota.Error)
	return rep
}

func (r *Runner) runSync(ctx context.Context, args []string, stdout, stderr io.Writer, env map[string]string) int {
	wantJSON := hasJSONFlag(args)

	fs := flag.NewFlagSet("sync", flag.ContinueOnError)
	if wantJSON {
		fs.SetOutput(io.Discard)
	} else {
		fs.SetOutput(stderr)
	}
	target := fs.String("target", "all", "sync target (all|quota|pricing)")
	scope := fs.String("scope", "", "target quota scope token (for --target quota)")
	cfgPath := fs.String("config", "", "explicit config path")
	cwdFlag := fs.String("cwd", "", "workspace working directory")
	hostFlag := fs.String("host", "", "host identifier")
	force := fs.Bool("force", false, "bypass cooldown/staleness (never bypasses offline or active flock)")
	background := fs.Bool("background", false, "background detached mode")
	asJSON := fs.Bool("json", false, "output structured redacted JSON")
	offline := fs.Bool("offline", false, "enforce fail-closed offline mode")

	if err := fs.Parse(args); err != nil {
		if wantJSON {
			writeSyncJSONError(stdout, "invalid_args", err.Error())
		}
		return 2
	}
	if fs.NArg() > 0 {
		msg := fmt.Sprintf("unexpected arguments: %v", fs.Args())
		if *asJSON || wantJSON {
			writeSyncJSONError(stdout, "invalid_args", msg)
		} else if stderr != nil {
			_, _ = fmt.Fprintln(stderr, msg)
		}
		return 2
	}
	if r.deps.Sync == nil {
		if *asJSON {
			writeSyncJSONError(stdout, "unavailable", "sync service unavailable")
		} else if stderr != nil {
			_, _ = fmt.Fprintln(stderr, "sync service unavailable")
		}
		return 1
	}

	cwdExplicit := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "cwd" {
			cwdExplicit = true
		}
	})
	var cwd string
	if cwdExplicit {
		if strings.TrimSpace(*cwdFlag) != "" {
			cwd = *cwdFlag
		}
	} else if env != nil && strings.TrimSpace(env["PWD"]) != "" {
		cwd = env["PWD"]
	}
	explicitCfg := strings.TrimSpace(*cfgPath)

	rep, code, err := r.deps.Sync.Sync(ctx, port.SyncRequest{
		Target:              strings.TrimSpace(*target),
		Scope:               strings.TrimSpace(*scope),
		ConfigPath:          explicitCfg,
		IsCLIExplicitConfig: explicitCfg != "",
		CWD:                 cwd,
		HostID:              strings.TrimSpace(*hostFlag),
		Env:                 env,
		Force:               *force,
		Background:          *background,
		Offline:             *offline,
	})
	if code == 2 {
		msg := "invalid arguments"
		if err != nil {
			msg = err.Error()
		}
		if *asJSON {
			writeSyncJSONError(stdout, "invalid_args", msg)
		} else if stderr != nil {
			_, _ = fmt.Fprintln(stderr, layout.RedactText(msg))
		}
		return 2
	}

	rep = redactSyncReport(rep)
	if *asJSON {
		enc, _ := json.Marshal(rep)
		if stdout != nil {
			_, _ = fmt.Fprintln(stdout, string(enc))
		}
		return code
	}

	if stdout != nil {
		if rep.Offline {
			_, _ = fmt.Fprintf(stdout, "sync skipped (offline: %s)\n", rep.Pricing.Reason)
		} else {
			_, _ = fmt.Fprintf(stdout, "pricing: %s (models=%d)\nquota(agy): %s (buckets=%d)\n",
				rep.Pricing.Status, rep.Pricing.Models, rep.Quota.Status, rep.Quota.Buckets)
		}
	}
	return code
}
