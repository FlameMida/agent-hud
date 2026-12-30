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

func redactSyncReport(rep port.SyncReport) port.SyncReport {
	rep.Pricing.Source = layout.RedactText(rep.Pricing.Source)
	rep.Pricing.Reason = layout.RedactText(rep.Pricing.Reason)
	rep.Pricing.Error = layout.RedactText(rep.Pricing.Error)
	rep.Quota.ScopeLabel = layout.RedactText(rep.Quota.ScopeLabel)
	rep.Quota.Reason = layout.RedactText(rep.Quota.Reason)
	rep.Quota.Error = layout.RedactText(rep.Quota.Error)
	return rep
}

type syncCmdParams struct {
	Target     string
	Scope      string
	ConfigPath string
	CWD        string
	Host       string
	Force      bool
	Background bool
	AsJSON     bool
	Offline    bool
}

func (r *Runner) execSync(ctx context.Context, p syncCmdParams, stdout, stderr io.Writer, env map[string]string) int {
	if r.deps.Sync == nil {
		if p.AsJSON {
			writeJSONError(stdout, "unavailable", "sync service unavailable")
		} else if stderr != nil {
			_, _ = fmt.Fprintln(stderr, "sync service unavailable")
		}
		return 1
	}

	explicitCfg := strings.TrimSpace(p.ConfigPath)

	rep, code, err := r.deps.Sync.Sync(ctx, port.SyncRequest{
		Target:              strings.TrimSpace(p.Target),
		Scope:               strings.TrimSpace(p.Scope),
		ConfigPath:          explicitCfg,
		IsCLIExplicitConfig: explicitCfg != "",
		CWD:                 p.CWD,
		HostID:              strings.TrimSpace(p.Host),
		Env:                 env,
		Force:               p.Force,
		Background:          p.Background,
		Offline:             p.Offline,
	})
	if code == 2 {
		msg := "invalid arguments"
		if err != nil {
			msg = err.Error()
		}
		if p.AsJSON {
			writeJSONError(stdout, "invalid_args", msg)
		} else if stderr != nil {
			_, _ = fmt.Fprintln(stderr, layout.RedactText(msg))
		}
		return 2
	}

	rep = redactSyncReport(rep)
	if p.AsJSON {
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
