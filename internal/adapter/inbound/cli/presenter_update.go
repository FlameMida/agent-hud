package cli

import (
	"strings"

	"github.com/FlameMida/agent-hud/internal/port"
)

func isFilteredNonWindowsCleanup(a port.PostApplyAction) bool {
	return a.ID == "windows.old_cleanup" && a.Status == "skipped" && a.Message == ""
}

// isUpdateActionBenignSkipped enforces the exact positive allowlist per action ID
// from final-cli-v1-mapping.md so failures, foreign files, corrupt metadata, and
// unknown/unclassified skip reasons are NEVER folded.
func isUpdateActionBenignSkipped(a port.PostApplyAction) bool {
	if a.Status != "skipped" {
		return false
	}
	switch a.ID {
	case "windows.old_cleanup":
		return a.Message == ""
	case "path.symlink":
		switch a.Message {
		case "up_to_date", "not_managed", "not_applicable", "opt_out":
			return true
		}
	case "pi.package":
		switch a.Message {
		case "not_installed", "up_to_date":
			return true
		}
	case "host.claude.skill", "host.agy.skill", "host.codex.skill":
		switch a.Message {
		case "not_installed", "missing", "up_to_date", "skipped_opt_out":
			return true
		}
	case "daemon.recycle":
		switch a.Message {
		case "not_running", "up_to_date":
			return true
		}
	}
	return false
}

func (p *cliPresenter) updateActionLabel(id string) string {
	switch id {
	case "path.symlink":
		return p.t("cli.out.update.action.path_symlink", nil)
	case "pi.package":
		return p.t("cli.out.update.action.pi_package", nil)
	case "daemon.recycle":
		return p.t("cli.out.update.action.daemon_recycle", nil)
	case "post_apply.exec":
		return p.t("cli.out.update.action.post_apply_exec", nil)
	case "windows.old_cleanup":
		return p.t("cli.out.update.action.windows_old_cleanup", nil)
	default:
		if strings.HasPrefix(id, "host.") && strings.HasSuffix(id, ".skill") {
			host := strings.TrimSuffix(strings.TrimPrefix(id, "host."), ".skill")
			return p.t("cli.out.update.action.skill", map[string]any{"Host": p.hostLabel(host)})
		}
		return redactSafeText(id)
	}
}

func (p *cliPresenter) updateReasonText(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	// Structured "<reason>: <detail>" prefix localization.
	if prefix, detail, ok := strings.Cut(s, ":"); ok {
		code := strings.TrimSpace(prefix)
		rest := strings.TrimSpace(detail)
		if loc, found := p.tryT("cli.out.update.reason."+code, nil); found {
			if rest != "" {
				return loc + " (" + redactSafeText(rest) + ")"
			}
			return loc
		}
	}
	if loc, found := p.tryT("cli.out.update.reason."+s, nil); found {
		return loc
	}
	return redactSafeText(s)
}

func (p *cliPresenter) formatUpdateActionDetail(a port.PostApplyAction) string {
	msg := strings.TrimSpace(a.Message)
	switch a.Status {
	case "fixed":
		statusLbl := p.t("cli.out.status.updated", nil)
		if a.ID == "daemon.recycle" || a.ID == "windows.old_cleanup" {
			statusLbl = p.t("cli.out.status.fixed", nil)
		}
		if msg == "" || strings.EqualFold(msg, "updated") || strings.EqualFold(msg, "fixed") || strings.EqualFold(msg, a.Status) {
			return statusLbl
		}
		return statusLbl + " (" + p.updateReasonText(msg) + ")"
	case "failed":
		statusLbl := p.t("cli.out.status.failed", nil)
		if msg == "" || strings.EqualFold(msg, "failed") {
			return statusLbl
		}
		return statusLbl + " (" + p.updateReasonText(msg) + ")"
	default: // skipped or other
		statusLbl := p.t("cli.out.status.skipped", nil)
		if a.Status != "" && a.Status != "skipped" {
			statusLbl = redactSafeText(a.Status)
		}
		// Never emit duplicate "skipped (skipped)".
		if msg == "" || strings.EqualFold(msg, a.Status) || strings.EqualFold(msg, "skipped") {
			return statusLbl
		}
		return statusLbl + " (" + p.updateReasonText(msg) + ")"
	}
}

func (p *cliPresenter) renderUpdateActions(actions []port.PostApplyAction, postCommitWarnings []string) {
	var shown []port.PostApplyAction
	foldedCount := 0

	for _, a := range actions {
		if isFilteredNonWindowsCleanup(a) {
			continue
		}
		if !p.verbose && isUpdateActionBenignSkipped(a) {
			foldedCount++
			continue
		}
		shown = append(shown, a)
	}

	var b strings.Builder
	if p.verbose && len(shown) > 0 {
		b.WriteString("\n")
		b.WriteString(p.outS(p.stAccent, p.t("cli.out.update.reconcile_section", nil)))
		b.WriteString("\n")
	}

	maxW := 0
	labels := make([]string, len(shown))
	for i, a := range shown {
		labels[i] = p.updateActionLabel(a.ID)
		if w := displayWidth(labels[i]); w > maxW {
			maxW = w
		}
	}
	warnLabel := p.t("cli.out.update.post_commit_warn", nil)
	if len(postCommitWarnings) > 0 {
		if w := displayWidth(warnLabel); w > maxW {
			maxW = w
		}
	}
	colW := maxW + 3

	for i, a := range shown {
		var mark string
		switch {
		case a.Status == "fixed":
			mark = p.okMark()
		case a.Status == "failed":
			mark = p.warnMark()
		case !isUpdateActionBenignSkipped(a):
			mark = p.warnMark()
		default:
			mark = p.skipMark()
		}
		b.WriteString("  ")
		b.WriteString(mark)
		b.WriteString(" ")
		b.WriteString(padRightDisplay(labels[i], colW))
		b.WriteString(p.formatUpdateActionDetail(a))
		b.WriteString("\n")
	}

	for _, w := range postCommitWarnings {
		b.WriteString("  ")
		b.WriteString(p.warnMark())
		b.WriteString(" ")
		b.WriteString(padRightDisplay(warnLabel, colW))
		b.WriteString(p.outS(p.stWarn, redactSafeText(w)))
		b.WriteString("\n")
	}

	if !p.verbose && foldedCount > 0 {
		key := "cli.out.update.folded_other"
		if len(shown) == 0 && len(postCommitWarnings) == 0 {
			key = "cli.out.update.folded_all"
		}
		b.WriteString("  ")
		b.WriteString(p.dotMark())
		b.WriteString(" ")
		b.WriteString(p.outS(p.stMuted, p.t(key, map[string]any{"Count": foldedCount})))
		b.WriteString("\n")
	}

	p.writeOut(b.String())
}

// RenderUpdate formats an UpdateReport for human terminal consumption across stdout/stderr.
// It strictly preserves the service exit code (returned by caller, never altered here).
func (p *cliPresenter) RenderUpdate(rep port.UpdateReport, forceFlag bool, svcErr error) {
	curVer := formatVersionLabel(rep.CurrentVersion)
	prevVer := formatVersionLabel(rep.PreviousVersion)
	latestVer := formatVersionLabel(rep.LatestVersion)

	switch rep.Action {
	case "updated":
		var b strings.Builder
		b.WriteString(p.okMark())
		b.WriteString(" ")
		if prevVer != "" && curVer != "" && prevVer != curVer {
			b.WriteString(p.outS(p.stBold, p.t("cli.out.update.updated_arrow", nil)))
			b.WriteString("  ")
			b.WriteString(p.outS(p.stMuted, prevVer))
			b.WriteString(" ")
			b.WriteString(p.arrow())
			b.WriteString(" ")
			b.WriteString(p.outS(p.stCyan, curVer))
		} else {
			b.WriteString(p.outS(p.stBold, p.t("cli.out.update.updated_to", nil)))
			if curVer != "" {
				b.WriteString(" ")
				b.WriteString(p.outS(p.stCyan, curVer))
			}
		}
		if p.verbose && strings.TrimSpace(rep.DownloadSource) != "" {
			b.WriteString("  ")
			b.WriteString(p.outS(p.stMuted, "("+p.t("cli.out.update.source", map[string]any{"Source": redactSafeText(rep.DownloadSource)})+")"))
		}
		b.WriteString("\n")
		if p.verbose && strings.TrimSpace(rep.BinaryPath) != "" {
			b.WriteString("  ")
			b.WriteString(p.outS(p.stMuted, p.t("cli.out.update.binary", nil)))
			b.WriteString("  ")
			b.WriteString(redactSafePath(rep.BinaryPath))
			b.WriteString("\n")
		}
		p.writeOut(b.String())
		p.renderUpdateActions(rep.PostApplyActions, rep.PostCommitWarnings)

	case "up_to_date":
		var b strings.Builder
		b.WriteString(p.okMark())
		b.WriteString(" ")
		b.WriteString(p.outS(p.stBold, p.t("cli.out.update.up_to_date", nil)))
		if curVer != "" {
			b.WriteString("  ")
			b.WriteString(p.outS(p.stCyan, curVer))
		}
		if forceFlag && rep.Mode == "off" {
			b.WriteString("  ")
			b.WriteString(p.outS(p.stMuted, "("+p.t("cli.out.update.force_bypass", nil)+")"))
		}
		b.WriteString("\n")
		p.writeOut(b.String())

	case "update_available":
		var b strings.Builder
		b.WriteString(p.upMark())
		b.WriteString(" ")
		b.WriteString(p.outS(p.stBold, p.t("cli.out.update.available", nil)))
		if curVer != "" && latestVer != "" {
			b.WriteString("  ")
			b.WriteString(p.outS(p.stMuted, curVer))
			b.WriteString(" ")
			b.WriteString(p.arrow())
			b.WriteString(" ")
			b.WriteString(p.outS(p.stCyan, latestVer))
		} else if latestVer != "" {
			b.WriteString("  ")
			b.WriteString(p.outS(p.stCyan, latestVer))
		}
		b.WriteString("\n  ")
		b.WriteString(p.outS(p.stMuted, "→ "+p.t("cli.out.update.run_upgrade", nil)))
		b.WriteString("\n")
		p.writeOut(b.String())

	case "post_applied":
		var b strings.Builder
		b.WriteString(p.okMark())
		b.WriteString(" ")
		b.WriteString(p.outS(p.stBold, p.t("cli.out.update.post_applied", nil)))
		if curVer != "" {
			b.WriteString("  ")
			b.WriteString(p.outS(p.stCyan, curVer))
		}
		b.WriteString("\n")
		p.writeOut(b.String())
		p.renderUpdateActions(rep.PostApplyActions, rep.PostCommitWarnings)

	case "skipped":
		var b strings.Builder
		isWarn := false
		switch rep.Reason {
		case "superseded", "attempt_superseded", "unmanaged_binary", "stable_binary_missing", "repo_overlap", "invalid_data_dir":
			isWarn = true
		}
		if isWarn {
			b.WriteString(p.warnMark())
			b.WriteString(" ")
			b.WriteString(p.outS(p.stBold, p.t("cli.out.update.skipped_prefix", nil)))
		} else {
			b.WriteString(p.skipMark())
			b.WriteString(" ")
			b.WriteString(p.outS(p.stMuted, p.t("cli.out.update.skipped_prefix", nil)))
		}
		if reasonText := p.updateReasonText(rep.Reason); reasonText != "" {
			b.WriteString("  ")
			b.WriteString(p.outS(p.stMuted, reasonText))
		}
		b.WriteString("\n")
		p.writeOut(b.String())

	default: // "failed" or unknown failure
		errMsg := strings.TrimSpace(rep.Error)
		if errMsg == "" && svcErr != nil {
			errMsg = svcErr.Error()
		}
		if errMsg == "" && rep.Reason != "" {
			errMsg = p.updateReasonText(rep.Reason)
		} else {
			errMsg = redactSafeText(errMsg)
		}
		prefix := p.t("cli.out.update.failed_prefix", nil)
		header := joinLocalizedColon(prefix, p.errS(p.stCrit, "✗ "+prefix), errMsg)
		hint := p.errS(p.stMuted, "  → "+p.t("cli.out.update.failed_hint", nil))
		p.writeErr(header + "\n" + hint + "\n")
	}
}
