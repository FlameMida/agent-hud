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

func (r *Runner) runUninstall(ctx context.Context, args []string, stdout, stderr io.Writer, env map[string]string) int {
	wantJSON := hasJSONFlag(args)
	fs := flag.NewFlagSet("uninstall", flag.ContinueOnError)
	if wantJSON {
		fs.SetOutput(io.Discard)
	} else if stderr != nil {
		fs.SetOutput(stderr)
	}

	planFlag := fs.Bool("plan", false, "preview uninstall plan without acquiring locks or modifying disk")
	applyFlag := fs.Bool("apply", false, "execute recoverable two-phase uninstall")
	hostsFlag := fs.String("hosts", "", "target hosts (all|<h1,h2>)")
	purgeCache := fs.Bool("purge-cache", false, "purge whitelisted cache files in Phase B")
	purgeConfig := fs.Bool("purge-config", false, "purge whitelisted config files in Phase B")
	purgePiPkg := fs.Bool("purge-pi-package", false, "purge manifest-owned extracted pi-package files in Phase B")
	purgeBinary := fs.Bool("purge-binary", false, "purge managed stable binary in Phase B")
	purgeMode := fs.String("purge", "", "purge preset (only 'all' is supported)")
	confirmPurge := fs.Bool("confirm-purge", false, "explicitly confirm irreversible Phase B purge options")
	resume := fs.Bool("resume", false, "resume an unfinished uninstall journal")
	expectedRunID := fs.String("expected-run-id", "", "require the unfinished uninstall journal runId to match before resuming")
	cwdFlag := fs.String("cwd", "", "workspace working directory")
	asJSON := fs.Bool("json", false, "output structured JSON")

	emitErr := func(code, msg string, exitCode int) int {
		if wantJSON || *asJSON {
			writeJSONError(stdout, code, msg)
		} else if stderr != nil {
			_, _ = fmt.Fprintln(stderr, layout.RedactText(msg))
		}
		return exitCode
	}

	if err := fs.Parse(args); err != nil {
		return emitErr("invalid_args", err.Error(), 2)
	}
	if fs.NArg() > 0 {
		return emitErr("invalid_args", fmt.Sprintf("unexpected arguments: %v", fs.Args()), 2)
	}
	if *planFlag == *applyFlag {
		return emitErr("invalid_args", "exactly one of --plan or --apply must be specified", 2)
	}
	if r.deps.Uninstall == nil {
		return emitErr("unavailable", "uninstall service unavailable", 1)
	}

	visited := make(map[string]bool)
	fs.Visit(func(f *flag.Flag) {
		visited[f.Name] = true
	})

	purgeAll := false
	if visited["purge"] {
		if strings.ToLower(strings.TrimSpace(*purgeMode)) != "all" {
			return emitErr("invalid_args", fmt.Sprintf("invalid --purge value %q (expected 'all')", *purgeMode), 2)
		}
		purgeAll = true
	}
	purgeExplicit := visited["purge-cache"] || visited["purge-config"] ||
		visited["purge-pi-package"] || visited["purge-binary"] || visited["purge"]

	var hosts []string
	if visited["hosts"] {
		raw := strings.ToLower(strings.TrimSpace(*hostsFlag))
		if raw == "all" {
			hosts = []string{"claude", "agy", "pi", "codex"}
		} else {
			hosts = splitCSVHosts(*hostsFlag)
		}
	}

	req := port.UninstallRequest{
		Hosts:          hosts,
		HostsExplicit:  visited["hosts"],
		PurgeCache:     *purgeCache,
		PurgeConfig:    *purgeConfig,
		PurgePiPackage: *purgePiPkg,
		PurgeBinary:    *purgeBinary,
		PurgeAll:       purgeAll,
		PurgeExplicit:  purgeExplicit,
		ConfirmPurge:   *confirmPurge,
		Resume:         *resume,
		ExpectedRunID:  strings.TrimSpace(*expectedRunID),
		CWD:            resolveCLICWD(fs, *cwdFlag, env),
		Env:            env,
	}

	if *planFlag {
		plan, err := r.deps.Uninstall.Plan(ctx, req)
		if err != nil {
			return emitErr("invalid_args", err.Error(), 2)
		}
		if *asJSON {
			enc, _ := json.MarshalIndent(plan, "", "  ")
			if stdout != nil {
				_, _ = fmt.Fprintln(stdout, string(enc))
			}
			return 0
		}
		if stdout != nil {
			_, _ = fmt.Fprintf(stdout, "uninstall plan: ok=%v unfinished_journal=%v confirm_purge=%v steps=%d\n",
				plan.OK, plan.HasUnfinishedJournal, plan.RequiresConfirmPurge, len(plan.Steps))
			for _, st := range plan.Steps {
				_, _ = fmt.Fprintf(stdout, "  [%s] %s (%s)\n", st.Phase, st.ID, st.Action)
			}
			for _, b := range plan.BlockingReasons {
				_, _ = fmt.Fprintf(stdout, "  blocked: %s\n", b)
			}
			for _, note := range plan.ManualFollowups {
				_, _ = fmt.Fprintf(stdout, "  note: %s\n", note)
			}
		}
		return 0
	}

	rep, exitCode, err := r.deps.Uninstall.Apply(ctx, req)
	if *asJSON {
		if exitCode == 2 {
			code := rep.ErrorCode
			if code == "" {
				code = "invalid_args"
			}
			msg := rep.Error
			if msg == "" && err != nil {
				msg = err.Error()
			}
			writeJSONError(stdout, code, msg)
			return 2
		}
		enc, _ := json.MarshalIndent(rep, "", "  ")
		if stdout != nil {
			_, _ = fmt.Fprintln(stdout, string(enc))
		}
		return exitCode
	}

	if err != nil && stderr != nil {
		_, _ = fmt.Fprintln(stderr, layout.RedactText(err.Error()))
	}
	if stdout != nil && err == nil {
		_, _ = fmt.Fprintf(stdout, "uninstall ok (runId=%s resumed=%v manualActionRequired=%v)\n",
			rep.RunID, rep.Resumed, rep.ManualActionRequired)
		for _, st := range rep.Steps {
			_, _ = fmt.Fprintf(stdout, "  [%s] %s: %s\n", st.Phase, st.ID, st.Status)
		}
		for _, note := range rep.ManualFollowups {
			_, _ = fmt.Fprintf(stdout, "  note: %s\n", note)
		}
	}
	return exitCode
}
