package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/FlameMida/agent-hud/internal/domain/layout"
	"github.com/FlameMida/agent-hud/internal/port"
)

type uninstallCmdParams struct {
	Plan          bool
	Apply         bool
	HostsFlag     string
	HostsChanged  bool
	PurgeCache    bool
	PurgeConfig   bool
	PurgePiPkg    bool
	PurgeBinary   bool
	PurgeMode     string
	PurgeChanged  bool
	PurgeExplicit bool
	ConfirmPurge  bool
	Resume        bool
	ExpectedRunID string
	CWDFlag       string
	CWD           string
	AsJSON        bool
}

func (r *Runner) execUninstall(ctx context.Context, p uninstallCmdParams, stdout, stderr io.Writer, env map[string]string) int {
	emitErr := func(code, msg string, exitCode int) int {
		if p.AsJSON {
			writeJSONError(stdout, code, msg)
		} else if stderr != nil {
			_, _ = fmt.Fprintln(stderr, layout.RedactText(msg))
		}
		return exitCode
	}

	if p.Plan == p.Apply {
		return emitErr("invalid_args", "exactly one of --plan or --apply must be specified", 2)
	}
	if r.deps.Uninstall == nil {
		return emitErr("unavailable", "uninstall service unavailable", 1)
	}

	purgeAll := false
	if p.PurgeChanged {
		if strings.ToLower(strings.TrimSpace(p.PurgeMode)) != "all" {
			return emitErr("invalid_args", fmt.Sprintf("invalid --purge value %q (expected 'all')", p.PurgeMode), 2)
		}
		purgeAll = true
	}

	var hosts []string
	if p.HostsChanged {
		raw := strings.ToLower(strings.TrimSpace(p.HostsFlag))
		if raw == "all" {
			hosts = []string{"claude", "agy", "pi", "codex"}
		} else {
			hosts = splitCSVHosts(p.HostsFlag)
		}
	}

	req := port.UninstallRequest{
		Hosts:          hosts,
		HostsExplicit:  p.HostsChanged,
		PurgeCache:     p.PurgeCache,
		PurgeConfig:    p.PurgeConfig,
		PurgePiPackage: p.PurgePiPkg,
		PurgeBinary:    p.PurgeBinary,
		PurgeAll:       purgeAll,
		PurgeExplicit:  p.PurgeExplicit,
		ConfirmPurge:   p.ConfirmPurge,
		Resume:         p.Resume,
		ExpectedRunID:  strings.TrimSpace(p.ExpectedRunID),
		CWD:            p.CWD,
		Env:            env,
	}

	if p.Plan {
		plan, err := r.deps.Uninstall.Plan(ctx, req)
		if err != nil {
			return emitErr("invalid_args", err.Error(), 2)
		}
		if p.AsJSON {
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
	if p.AsJSON {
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
