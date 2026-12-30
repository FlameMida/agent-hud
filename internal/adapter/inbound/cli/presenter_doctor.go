package cli

import (
	"fmt"
	"strings"

	"github.com/FlameMida/agent-hud/internal/port"
)

// isRepairActionBenignSkipped enforces the mandatory Status=="skipped" precondition
// and exact per-ID production-message allowlist from final-cli-v1-mapping.md.
func isRepairActionBenignSkipped(a port.RepairAction) bool {
	if a.Status != "skipped" {
		return false
	}
	msg := a.Message
	switch a.ID {
	case "orphans.sweep":
		return msg == "no stale temp files or dead locks found"
	case "path.symlink":
		switch msg {
		case "managed symlink is healthy", "not_applicable", "opt_out", "not_managed":
			return true
		}
	case "config.recover":
		return msg == "configuration is valid"
	case "host.claude":
		return msg == "claude statusLine and hooks are healthy" ||
			msg == "claude is not wired; doctor --fix does not auto-wire unselected hosts"
	case "host.agy":
		return msg == "agy statusLine and hooks are healthy" ||
			msg == "agy is not wired; doctor --fix does not auto-wire unselected hosts"
	case "host.pi":
		return msg == "pi extension wiring and embedded package are healthy" ||
			msg == "pi is not wired; doctor --fix does not auto-wire unselected hosts"
	case "host.codex":
		return msg == "codex wiring is healthy" ||
			msg == "codex is not wired; doctor --fix does not auto-wire unselected hosts"
	case "host.claude.skill":
		return msg == "skipped managed SKILL.md for claude (skipped_opt_out)"
	case "host.agy.skill":
		return msg == "skipped managed SKILL.md for agy (skipped_opt_out)"
	case "host.codex.skill":
		return msg == "skipped managed SKILL.md for codex (skipped_opt_out)"
	case "daemon.recycle":
		return msg == "companion daemon not running" || msg == "daemon version matches current binary"
	}
	return false
}

// RenderDoctor formats DoctorReport into Environment & Host Integrations sections
// with strict positive allowlist folding, non-blocking warnings, and zero ANSI on non-TTY/NO_COLOR.
func (p *cliPresenter) RenderDoctor(report port.DoctorReport) {
	var b strings.Builder

	ver := formatVersionLabel(report.BinaryVersion)
	b.WriteString(p.outS(p.stBold, p.t("cli.out.doctor.title", nil)))
	if ver != "" {
		b.WriteString(" ")
		b.WriteString(p.outS(p.stBadge, ver))
	}
	b.WriteString("\n\n")

	// Environment section
	b.WriteString(p.outS(p.stAccent, p.t("cli.out.doctor.sec.env", nil)))
	b.WriteString("\n")

	lblBin := p.t("cli.out.doctor.item.binary_path", nil)
	lblCfg := p.t("cli.out.doctor.item.config", nil)
	lblUpd := p.t("cli.out.doctor.item.updates", nil)
	lblDaemon := p.t("cli.out.doctor.item.daemon", nil)
	lblSec := p.t("cli.out.doctor.item.security", nil)

	envColW := 0
	for _, lbl := range []string{lblBin, lblCfg, lblUpd, lblDaemon, lblSec} {
		if w := displayWidth(lbl); w > envColW {
			envColW = w
		}
	}
	envColW += 3
	indentSub := strings.Repeat(" ", 4+envColW)
	attentionCount := 0

	// 1. Binary & PATH
	if report.Binary != nil {
		bin := report.Binary
		var mark, status string
		switch {
		case bin.PathShadowed:
			mark = p.warnMark()
			status = p.t("cli.out.doctor.path_shadowed", nil)
			attentionCount++
		case bin.PathEffective || (bin.StableExists && bin.InPath):
			mark = p.okMark()
			status = p.t("cli.out.doctor.path_ready", nil)
		case !bin.StableExists:
			mark = p.warnMark()
			status = p.t("cli.out.doctor.path_missing", nil)
			attentionCount++
		default:
			mark = p.warnMark()
			status = p.t("cli.out.doctor.path_not_in_path", nil)
			attentionCount++
		}
		detailPath := redactSafePath(bin.PathResolved)
		if detailPath == "" {
			detailPath = redactSafePath(bin.StablePath)
		}
		b.WriteString("  ")
		b.WriteString(mark)
		b.WriteString(" ")
		b.WriteString(padRightDisplay(lblBin, envColW))
		b.WriteString(status)
		if detailPath != "" {
			b.WriteString(" ")
			b.WriteString(p.outS(p.stMuted, "("+detailPath+")"))
		}
		b.WriteString("\n")

		if strings.TrimSpace(bin.MetadataWarning) != "" {
			attentionCount++
			b.WriteString(indentSub)
			b.WriteString(p.warnMark())
			b.WriteString(" ")
			b.WriteString(p.outS(p.stWarn, p.t("cli.out.doctor.path_meta_warn", nil)+": "+redactSafeText(bin.MetadataWarning)))
			b.WriteString("\n")
		}
		if strings.TrimSpace(bin.PublishLockWarning) != "" {
			attentionCount++
			b.WriteString(indentSub)
			b.WriteString(p.warnMark())
			b.WriteString(" ")
			b.WriteString(p.outS(p.stWarn, redactSafeText(bin.PublishLockWarning)))
			b.WriteString("\n")
		}
		if strings.TrimSpace(bin.PathGuidance) != "" {
			b.WriteString(indentSub)
			b.WriteString(p.outS(p.stMuted, "→ "+redactSafePath(bin.PathGuidance)))
			b.WriteString("\n")
		}
	}

	// 2. Config & smoke render
	{
		var mark, status string
		switch {
		case !report.ConfigValid:
			mark = p.critMark()
			status = p.t("cli.out.doctor.config_invalid", nil)
			if strings.TrimSpace(report.ConfigError) != "" {
				status += " (" + redactSafeText(report.ConfigError) + ")"
			}
			attentionCount++
		case !report.SmokeRenderOK:
			mark = p.critMark()
			status = p.t("cli.out.doctor.smoke_failed", nil)
			attentionCount++
		default:
			mark = p.okMark()
			status = p.t("cli.out.doctor.config_valid", nil)
		}
		b.WriteString("  ")
		b.WriteString(mark)
		b.WriteString(" ")
		b.WriteString(padRightDisplay(lblCfg, envColW))
		b.WriteString(status)
		b.WriteString("\n")
	}

	// 3. Updates
	if report.Update != nil {
		u := report.Update
		mode := u.Mode
		if mode == "" {
			mode = "auto"
		}
		if u.UpdateAvailable && strings.TrimSpace(u.LatestVersion) != "" {
			attentionCount++
			b.WriteString("  ")
			b.WriteString(p.warnMark())
			b.WriteString(" ")
			b.WriteString(padRightDisplay(lblUpd, envColW))
			b.WriteString(p.t("cli.out.doctor.update_available", map[string]any{
				"Latest":  formatVersionLabel(u.LatestVersion),
				"Current": formatVersionLabel(u.CurrentVersion),
				"Mode":    redactSafeText(mode),
			}))
			b.WriteString("\n")
			b.WriteString(indentSub)
			b.WriteString(p.outS(p.stMuted, "→ "+p.t("cli.out.update.run_upgrade", nil)))
			b.WriteString("\n")
		} else {
			b.WriteString("  ")
			b.WriteString(p.okMark())
			b.WriteString(" ")
			b.WriteString(padRightDisplay(lblUpd, envColW))
			b.WriteString(p.t("cli.out.doctor.update_up_to_date", map[string]any{"Mode": redactSafeText(mode)}))
			b.WriteString("\n")
		}
	}

	// 4. Daemon
	if report.Daemon != nil {
		d := report.Daemon
		b.WriteString("  ")
		switch {
		case d.Running && d.VersionMismatch:
			attentionCount++
			b.WriteString(p.warnMark())
			b.WriteString(" ")
			b.WriteString(padRightDisplay(lblDaemon, envColW))
			b.WriteString(p.t("cli.out.doctor.daemon_outdated", map[string]any{
				"Version": formatVersionLabel(d.Version),
				"PID":     d.PID,
				"Conns":   d.ActiveConnections,
			}))
			b.WriteString("\n")
			b.WriteString(indentSub)
			b.WriteString(p.outS(p.stMuted, "→ "+p.t("cli.out.doctor.daemon_fix_hint", nil)))
			b.WriteString("\n")
		case d.StaleSocket:
			attentionCount++
			b.WriteString(p.warnMark())
			b.WriteString(" ")
			b.WriteString(padRightDisplay(lblDaemon, envColW))
			b.WriteString(p.t("cli.out.doctor.daemon_stale", nil))
			b.WriteString("\n")
			b.WriteString(indentSub)
			b.WriteString(p.outS(p.stMuted, "→ "+p.t("cli.out.doctor.daemon_stale_hint", nil)))
			b.WriteString("\n")
		case strings.TrimSpace(d.Warning) != "":
			attentionCount++
			b.WriteString(p.warnMark())
			b.WriteString(" ")
			b.WriteString(padRightDisplay(lblDaemon, envColW))
			b.WriteString(p.t("cli.out.doctor.daemon_warn", map[string]any{"Warning": redactSafeText(d.Warning)}))
			b.WriteString("\n")
		case d.Running:
			b.WriteString(p.okMark())
			b.WriteString(" ")
			b.WriteString(padRightDisplay(lblDaemon, envColW))
			b.WriteString(p.t("cli.out.doctor.daemon_running", map[string]any{
				"Version": formatVersionLabel(d.Version),
				"PID":     d.PID,
				"Conns":   d.ActiveConnections,
			}))
			b.WriteString("\n")
		default:
			b.WriteString(p.okMark())
			b.WriteString(" ")
			b.WriteString(padRightDisplay(lblDaemon, envColW))
			b.WriteString(p.t("cli.out.doctor.daemon_not_running", nil))
			b.WriteString("\n")
		}
	}

	// 5. Security warnings
	for _, w := range report.SecurityWarnings {
		attentionCount++
		b.WriteString("  ")
		b.WriteString(p.warnMark())
		b.WriteString(" ")
		b.WriteString(padRightDisplay(lblSec, envColW))
		b.WriteString(p.outS(p.stWarn, p.t("doctor.security_blocked", map[string]any{"Key": redactSafeText(w.BlockedKey)})))
		b.WriteString("\n")
	}

	// Host Integrations section
	if len(report.Hosts) > 0 {
		b.WriteString("\n")
		b.WriteString(p.outS(p.stAccent, p.t("cli.out.doctor.sec.hosts", nil)))
		b.WriteString("\n")

		var shownHosts []port.HostCheck
		var foldedNames []string
		for _, h := range report.Hosts {
			if !p.verbose && isHostSafelyFoldable(h, false) {
				foldedNames = append(foldedNames, p.hostLabel(h.Host))
				continue
			}
			shownHosts = append(shownHosts, h)
		}

		hostColW := envColW
		for _, h := range shownHosts {
			if w := displayWidth(p.hostLabel(h.Host)) + 3; w > hostColW {
				hostColW = w
			}
		}

		for _, h := range shownHosts {
			mark, desc, hasIssue := p.describeDoctorHost(h)
			if hasIssue {
				attentionCount++
			}
			b.WriteString("  ")
			b.WriteString(mark)
			b.WriteString(" ")
			b.WriteString(padRightDisplay(p.hostLabel(h.Host), hostColW))
			b.WriteString(desc)
			b.WriteString("\n")
		}

		if len(foldedNames) > 0 {
			b.WriteString("  ")
			b.WriteString(p.dotMark())
			b.WriteString(" ")
			b.WriteString(p.outS(p.stMuted, p.t("cli.out.doctor.hosts_folded", map[string]any{
				"Count": len(foldedNames),
				"Hosts": strings.Join(foldedNames, p.formatListSep()),
			})))
			b.WriteString("\n")
		}
	}

	// Footer summary
	b.WriteString("\n")
	switch {
	case !report.OK:
		b.WriteString(p.critMark())
		b.WriteString(" ")
		b.WriteString(p.outS(p.stCrit, p.t("doctor.issues_found", nil)))
	case attentionCount > 0:
		b.WriteString(p.warnMark())
		b.WriteString(" ")
		b.WriteString(p.outS(p.stWarn, p.t("cli.out.doctor.attention_summary", map[string]any{"Count": attentionCount})))
	default:
		b.WriteString(p.okMark())
		b.WriteString(" ")
		b.WriteString(p.outS(p.stOK, p.t("doctor.ok", nil)))
	}
	b.WriteString("\n")

	p.writeOut(b.String())
}

func (p *cliPresenter) describeDoctorHost(h port.HostCheck) (mark string, desc string, hasIssue bool) {
	hasSkillIssue := h.SkillStatus == "error" || h.SkillStatus == "foreign_preserved" || h.SkillStatus == "drifted" || strings.TrimSpace(h.SkillError) != ""
	hasInspectErr := !h.Detected && !h.Wired && h.StatusMessage != "" && h.StatusMessage != "not detected" && h.StatusMessage != "not wired"

	var extras []string
	if h.SettingsPath != "" && (h.Wired || h.Detected || p.verbose) {
		extras = append(extras, redactSafePath(h.SettingsPath))
	}
	if h.WireStateDrift {
		if strings.Contains(h.StatusMessage, "corrupt_wire_state:") {
			extras = append(extras, redactSafeText(h.StatusMessage))
		} else {
			extras = append(extras, p.t("cli.out.doctor.host_drift", nil))
		}
	} else if h.WireStatePresent && !h.Detected && !h.Wired {
		extras = append(extras, "wire-state")
	}
	if h.SkillStatus == "foreign_preserved" {
		extras = append(extras, "skill: "+p.updateReasonText("foreign_preserved"))
	} else if h.SkillStatus == "error" || strings.TrimSpace(h.SkillError) != "" {
		skMsg := redactSafeText(h.SkillError)
		if skMsg == "" {
			skMsg = "error"
		}
		extras = append(extras, "skill: "+skMsg)
	} else if !h.Detected && !h.Wired && (h.SkillStatus == "installed_managed" || h.SkillStatus == "outdated_managed") {
		extras = append(extras, "skill: "+p.updateReasonText(h.SkillStatus))
	}

	switch {
	case h.Wired && !h.WireStateDrift && !hasSkillIssue:
		mark = p.okMark()
		desc = p.t("cli.out.doctor.host_wired", nil)
	case h.Wired:
		mark = p.warnMark()
		desc = p.t("cli.out.doctor.host_wired", nil)
		hasIssue = true
	case h.ForeignOwner:
		mark = p.warnMark()
		desc = p.t("cli.out.doctor.host_foreign", nil)
		hasIssue = true
	case hasInspectErr:
		mark = p.warnMark()
		desc = p.t("cli.out.doctor.host_error", nil) + " (" + redactSafeText(h.StatusMessage) + ")"
		hasIssue = true
		extras = nil // StatusMessage already embedded
		if h.SkillStatus == "foreign_preserved" {
			extras = append(extras, "skill: "+p.updateReasonText("foreign_preserved"))
		} else if strings.TrimSpace(h.SkillError) != "" {
			extras = append(extras, "skill: "+redactSafeText(h.SkillError))
		}
	case h.WireStateDrift || hasSkillIssue:
		mark = p.warnMark()
		if h.Detected {
			desc = p.t("cli.out.doctor.host_detected_unwired", nil)
		} else {
			desc = p.t("cli.out.doctor.host_not_detected", nil)
		}
		hasIssue = true
	case h.Detected:
		mark = p.skipMark()
		desc = p.t("cli.out.doctor.host_detected_unwired", nil)
	default:
		mark = p.skipMark()
		desc = p.t("cli.out.doctor.host_not_detected", nil)
	}

	if len(extras) > 0 {
		desc += " " + p.outS(p.stMuted, "("+strings.Join(extras, " · ")+")")
	}
	return mark, desc, hasIssue
}

func (p *cliPresenter) repairActionLabel(a port.RepairAction) string {
	switch a.ID {
	case "orphans.sweep":
		return p.t("cli.out.doctor.item.orphans", nil)
	case "path.symlink":
		return p.t("cli.out.update.action.path_symlink", nil)
	case "config.recover":
		return p.t("cli.out.doctor.item.config", nil)
	case "daemon.recycle":
		return p.t("cli.out.doctor.item.daemon", nil)
	default:
		if strings.HasPrefix(a.ID, "host.") {
			rest := strings.TrimPrefix(a.ID, "host.")
			if h, suffix, ok := strings.Cut(rest, "."); ok {
				switch suffix {
				case "skill":
					return p.t("cli.out.update.action.skill", map[string]any{"Host": p.hostLabel(h)})
				case "hooks":
					return p.hostLabel(h) + " hooks"
				case "wire_state":
					return p.hostLabel(h) + " wire-state"
				}
			}
			return p.hostLabel(rest)
		}
		return redactSafeText(a.ID)
	}
}

func (p *cliPresenter) formatRepairActionMessage(a port.RepairAction) string {
	raw := strings.TrimSpace(a.Message)
	if a.ID == "daemon.recycle" && a.Status == "fixed" {
		low := strings.ToLower(raw)
		switch {
		case strings.Contains(low, "removed stale daemon socket") || strings.Contains(low, "removed_stale_socket"):
			return p.t("cli.out.doctor.fix_daemon_stale", nil)
		case strings.Contains(low, "gracefully shut down daemon") || strings.Contains(low, "terminated os-verified legacy daemon") || low == "shutdown":
			return p.t("cli.out.doctor.fix_daemon_stopped", nil)
		default:
			base := p.t("cli.out.doctor.fix_daemon_generic", nil)
			if raw != "" {
				return base + " (" + redactSafeText(raw) + ")"
			}
			return base
		}
	}
	if a.ID == "path.symlink" && a.Status == "failed" {
		// Preserve structured "<reason>: <detail>" prefix verbatim alongside localized explanation.
		safeRaw := redactSafeText(raw)
		if code, _, ok := strings.Cut(raw, ":"); ok {
			if loc, found := p.tryT("cli.out.update.reason."+strings.TrimSpace(code), nil); found {
				return loc + " (" + safeRaw + ")"
			}
		}
		return safeRaw
	}
	if raw == "" {
		return p.t("cli.out.status."+a.Status, nil)
	}
	return redactSafeText(raw)
}

func (p *cliPresenter) collectPostReportNotices(post port.DoctorReport, repOK bool, shownKeys map[string]bool) []string {
	var notices []string
	addIfNew := func(key, n string) {
		n = strings.TrimSpace(n)
		if n == "" || (key != "" && shownKeys[key]) {
			return
		}
		for _, ex := range notices {
			if ex == n {
				return
			}
		}
		notices = append(notices, n)
	}

	hasPostDiag := post.BinaryVersion != "" || post.ConfigValid || strings.TrimSpace(post.ConfigError) != "" || post.SmokeRenderOK || !repOK
	if hasPostDiag {
		if !post.ConfigValid {
			msg := p.t("cli.out.doctor.config_invalid", nil)
			if strings.TrimSpace(post.ConfigError) != "" {
				msg += ": " + redactSafeText(post.ConfigError)
			}
			addIfNew("config:invalid", msg)
		}
		if !post.SmokeRenderOK {
			addIfNew("smoke:failed", p.t("cli.out.doctor.smoke_failed", nil))
		}
	}
	if post.Binary != nil {
		if strings.TrimSpace(post.Binary.MetadataWarning) != "" {
			addIfNew("path:metadata", p.t("cli.out.doctor.path_meta_warn", nil)+": "+redactSafeText(post.Binary.MetadataWarning))
		}
		if strings.TrimSpace(post.Binary.PublishLockWarning) != "" {
			addIfNew("path:publish_lock", redactSafeText(post.Binary.PublishLockWarning))
		}
	}
	if post.Daemon != nil {
		if strings.TrimSpace(post.Daemon.Warning) != "" {
			addIfNew("daemon:warn", p.t("cli.out.doctor.daemon_warn", map[string]any{"Warning": redactSafeText(post.Daemon.Warning)}))
		} else if post.Daemon.StaleSocket {
			addIfNew("daemon:stale", p.t("cli.out.doctor.daemon_stale", nil))
		}
	}
	for _, sw := range post.SecurityWarnings {
		addIfNew("security:"+sw.BlockedKey, p.t("doctor.security_blocked", map[string]any{"Key": redactSafeText(sw.BlockedKey)}))
	}
	for _, h := range post.Hosts {
		hl := strings.ToLower(strings.TrimSpace(h.Host))
		if h.SkillStatus == "foreign_preserved" {
			addIfNew("host:"+hl+":skill", fmt.Sprintf("%s: skill %s", p.hostLabel(h.Host), p.updateReasonText("foreign_preserved")))
		} else if h.SkillStatus == "error" || strings.TrimSpace(h.SkillError) != "" {
			addIfNew("host:"+hl+":skill", fmt.Sprintf("%s: skill error (%s)", p.hostLabel(h.Host), redactSafeText(h.SkillError)))
		}
		if h.WireStateDrift && strings.Contains(h.StatusMessage, "corrupt_wire_state:") {
			addIfNew("host:"+hl+":wire_state", fmt.Sprintf("%s: %s", p.hostLabel(h.Host), redactSafeText(h.StatusMessage)))
		}
	}
	return notices
}

// RenderRepair formats RepairReport for doctor --fix with strict Status=="skipped"
// positive allowlist folding and unconditional PostReport non-benign inspection.
func (p *cliPresenter) RenderRepair(rep port.RepairReport) {
	var b strings.Builder

	ver := formatVersionLabel(rep.PostReport.BinaryVersion)
	b.WriteString(p.outS(p.stBold, p.t("cli.out.doctor.fix_title", nil)))
	if ver != "" {
		b.WriteString(" ")
		b.WriteString(p.outS(p.stBadge, ver))
	}
	b.WriteString("\n")

	fixedCount, skippedCount, failedCount := 0, 0, 0
	var shown []port.RepairAction
	foldedCount := 0

	for _, a := range rep.Actions {
		switch a.Status {
		case "fixed":
			fixedCount++
		case "skipped":
			skippedCount++
		case "failed":
			failedCount++
		}
		if !p.verbose && isRepairActionBenignSkipped(a) {
			foldedCount++
			continue
		}
		shown = append(shown, a)
	}

	colW := 0
	labels := make([]string, len(shown))
	for i, a := range shown {
		labels[i] = p.repairActionLabel(a)
		if w := displayWidth(labels[i]); w > colW {
			colW = w
		}
	}
	colW += 3

	shownKeys := make(map[string]bool, len(shown))
	for i, a := range shown {
		var mark string
		switch a.Status {
		case "fixed":
			mark = p.okMark()
		case "failed":
			mark = p.critMark()
		default:
			if isRepairActionBenignSkipped(a) {
				mark = p.skipMark()
			} else {
				mark = p.warnMark()
			}
		}
		msg := p.formatRepairActionMessage(a)
		if a.ID == "path.symlink" && a.Status == "failed" && strings.Contains(a.Message, "corrupt_metadata") {
			shownKeys["path:metadata"] = true
		} else if strings.HasPrefix(a.ID, "host.") {
			rest := strings.TrimPrefix(a.ID, "host.")
			if h, suffix, ok := strings.Cut(rest, "."); ok {
				hl := strings.ToLower(strings.TrimSpace(h))
				switch suffix {
				case "skill":
					shownKeys["host:"+hl+":skill"] = true
				case "wire_state":
					shownKeys["host:"+hl+":wire_state"] = true
				}
			}
		}

		b.WriteString("  ")
		b.WriteString(mark)
		b.WriteString(" ")
		b.WriteString(padRightDisplay(labels[i], colW))
		b.WriteString(msg)
		b.WriteString("\n")
	}

	if !p.verbose && foldedCount > 0 {
		b.WriteString("  ")
		b.WriteString(p.dotMark())
		b.WriteString(" ")
		b.WriteString(p.outS(p.stMuted, p.t("cli.out.doctor.fix_folded", map[string]any{"Count": foldedCount})))
		b.WriteString("\n")
	}

	// Unconditionally audit PostReport for non-benign residual issues whether rep.OK is true or false.
	postNotices := p.collectPostReportNotices(rep.PostReport, rep.OK, shownKeys)
	if len(postNotices) > 0 {
		b.WriteString("\n")
		b.WriteString(p.outS(p.stAccent, p.t("cli.out.doctor.fix_post_notices", nil)))
		b.WriteString("\n")
		for _, n := range postNotices {
			b.WriteString("  ")
			b.WriteString(p.warnMark())
			b.WriteString(" ")
			b.WriteString(p.outS(p.stWarn, n))
			b.WriteString("\n")
		}
	}

	// Footer summary
	summary := p.t("doctor.fix_summary", map[string]any{
		"Fixed":   fixedCount,
		"Skipped": skippedCount,
		"Failed":  failedCount,
	})
	if failedCount > 0 || !rep.OK {
		b.WriteString(p.critMark())
		b.WriteString(" ")
		b.WriteString(p.outS(p.stCrit, p.t("cli.out.doctor.fix_incomplete", nil)))
		b.WriteString("\n")
		b.WriteString(p.critMark())
		b.WriteString(" ")
		b.WriteString(p.outS(p.stCrit, summary))
	} else {
		b.WriteString(p.okMark())
		b.WriteString(" ")
		b.WriteString(p.outS(p.stOK, summary))
	}
	b.WriteString("\n")

	p.writeOut(b.String())
}
