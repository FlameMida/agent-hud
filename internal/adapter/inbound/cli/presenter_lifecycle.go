package cli

import (
	"fmt"
	"strings"

	"charm.land/lipgloss/v2"

	"github.com/FlameMida/agent-hud/internal/port"
)

// isUninstallStepBenignSkipped enforces the exact per-step-ID positive allowlist
// from final-cli-v1-mapping.md. Non-empty PreservedPaths / AffectedPaths, unknown
// messages, protected-binary skips, and all non-"skipped" statuses NEVER fold.
func isUninstallStepBenignSkipped(st port.UninstallStepResult) bool {
	if st.Status != "skipped" || len(st.PreservedPaths) > 0 || len(st.AffectedPaths) > 0 {
		return false
	}
	msg := st.Message
	if strings.HasPrefix(st.ID, "host.") {
		switch msg {
		case "", "not_wired", "not_installed":
			return true
		}
		return false
	}
	switch st.ID {
	case "daemon.shutdown":
		switch msg {
		case "", "not_running", "companion daemon not running":
			return true
		}
	case "purge.cache":
		switch msg {
		case "", "not_installed", "cache directory does not exist", "no removable cache files found":
			return true
		}
	case "purge.pi_package":
		switch msg {
		case "", "not_installed", "data directory does not exist", "no removable pi-package files found":
			return true
		}
	case "purge.config":
		switch msg {
		case "", "not_installed", "config directory does not exist", "no removable config files found":
			return true
		}
	case "purge.data_residuals":
		switch msg {
		case "", "not_installed", "data directory does not exist", "no removable data residual files found":
			return true
		}
	case "purge.binary":
		switch msg {
		case "", "not_installed", "stable binary directory does not exist", "stable binary does not exist":
			return true
		}
	}
	return false
}

// RenderPath formats PathConfigReport for `agent-hud path status|install|uninstall`.
// It independently surfaces MetadataWarning even when PATH is effectively configured,
// and redacts any failure details written to stderr.
func (p *cliPresenter) RenderPath(rep port.PathConfigReport, svcErr error) {
	isFailed := !rep.OK || rep.Action == "failed" || rep.Action == "partial_failure" || svcErr != nil
	if isFailed {
		errMsg := strings.TrimSpace(rep.Error)
		if errMsg == "" && svcErr != nil {
			errMsg = svcErr.Error()
		}
		if errMsg == "" && rep.Reason != "" {
			errMsg = p.updateReasonText(rep.Reason)
		} else {
			errMsg = redactSafeText(errMsg)
		}
		prefix := p.t("cli.out.path.failed", nil)
		var eb strings.Builder
		eb.WriteString(p.errS(p.stCrit, "✗ "+prefix))
		if errMsg != "" {
			eb.WriteString(": ")
			eb.WriteString(errMsg)
		}
		eb.WriteString("\n")
		if strings.TrimSpace(rep.MetadataWarning) != "" {
			eb.WriteString("  ")
			eb.WriteString(p.errS(p.stWarn, "! "+p.t("cli.out.path.meta_warning", nil)+": "+redactSafeText(rep.MetadataWarning)))
			eb.WriteString("\n")
		}
		if strings.TrimSpace(rep.PathGuidance) != "" {
			eb.WriteString("  ")
			eb.WriteString(p.errS(p.stMuted, "→ "+redactSafePath(rep.PathGuidance)))
			eb.WriteString("\n")
		}
		for _, pp := range rep.PreservedPaths {
			eb.WriteString("  ")
			eb.WriteString(p.errS(p.stWarn, "! "+p.t("cli.out.uninstall.preserved", nil)+": "+redactSafePath(pp)))
			eb.WriteString("\n")
		}
		for _, mf := range rep.ManualFollowups {
			eb.WriteString("  ")
			eb.WriteString(p.errS(p.stWarn, "! "+p.t("cli.out.path.followup", nil)+": "+redactSafeText(mf)))
			eb.WriteString("\n")
		}
		p.writeErr(eb.String())
		return
	}

	var b strings.Builder
	var detailParts []string
	statusReady := rep.Action == "configured" || rep.Action == "already_in_path" || rep.Action == "up_to_date"
	if rep.Operation == "status" && statusReady && rep.SymlinkPath != "" && rep.StablePath != "" {
		detailParts = append(detailParts, redactSafePath(rep.SymlinkPath)+" → "+redactSafePath(rep.StablePath))
	} else if rep.Operation != "status" || statusReady {
		if rep.SymlinkPath != "" {
			detailParts = append(detailParts, redactSafePath(rep.SymlinkPath))
		}
		if len(rep.RCFiles) > 0 {
			safeRCs := make([]string, 0, len(rep.RCFiles))
			for _, rc := range rep.RCFiles {
				if s := redactSafePath(rc); s != "" {
					safeRCs = append(safeRCs, s)
				}
			}
			if len(safeRCs) > 0 {
				detailParts = append(detailParts, strings.Join(safeRCs, p.formatListSep()))
			}
		}
		if rep.WindowsUserPath != "" && len(detailParts) == 0 {
			detailParts = append(detailParts, redactSafePath(rep.WindowsUserPath))
		}
		if rep.StablePath != "" && len(detailParts) == 0 {
			detailParts = append(detailParts, redactSafePath(rep.StablePath))
		}
	} else if rep.StablePath != "" {
		detailParts = append(detailParts, redactSafePath(rep.StablePath))
	}

	switch rep.Operation {
	case "install":
		if rep.Action == "skipped" {
			b.WriteString(p.skipMark())
			b.WriteString(" ")
			b.WriteString(p.outS(p.stBold, p.t("cli.out.path.skipped", nil)))
			if r := p.updateReasonText(rep.Reason); r != "" {
				b.WriteString("  ")
				b.WriteString(p.outS(p.stMuted, r))
			}
		} else {
			b.WriteString(p.okMark())
			b.WriteString(" ")
			b.WriteString(p.outS(p.stBold, p.t("cli.out.path.installed", nil)))
			if len(detailParts) > 0 {
				b.WriteString("  ")
				b.WriteString(p.outS(p.stMuted, strings.Join(detailParts, " · ")))
			}
		}
	case "uninstall":
		if rep.Action == "skipped" {
			b.WriteString(p.skipMark())
			b.WriteString(" ")
			b.WriteString(p.outS(p.stBold, p.t("cli.out.path.skipped", nil)))
			if r := p.updateReasonText(rep.Reason); r != "" {
				b.WriteString("  ")
				b.WriteString(p.outS(p.stMuted, r))
			}
		} else {
			b.WriteString(p.okMark())
			b.WriteString(" ")
			b.WriteString(p.outS(p.stBold, p.t("cli.out.path.uninstalled", nil)))
			if len(detailParts) > 0 {
				b.WriteString("  ")
				b.WriteString(p.outS(p.stMuted, strings.Join(detailParts, " · ")))
			}
		}
	default: // "status"
		switch {
		case strings.Contains(strings.ToLower(rep.Reason), "shadow"):
			b.WriteString(p.warnMark())
			b.WriteString(" ")
			b.WriteString(p.outS(p.stBold, p.t("cli.out.path.shadowed", nil)))
		case rep.Action == "configured" || rep.Action == "already_in_path" || rep.Action == "up_to_date":
			b.WriteString(p.okMark())
			b.WriteString(" ")
			b.WriteString(p.outS(p.stBold, p.t("cli.out.path.ready", nil)))
		default:
			b.WriteString(p.warnMark())
			b.WriteString(" ")
			b.WriteString(p.outS(p.stBold, p.t("cli.out.path.not_configured", nil)))
			if r := p.updateReasonText(rep.Reason); r != "" {
				detailParts = append([]string{r}, detailParts...)
			}
		}
		if len(detailParts) > 0 {
			b.WriteString("  ")
			b.WriteString(p.outS(p.stMuted, strings.Join(detailParts, " · ")))
		}
	}
	b.WriteString("\n")

	// Independently surface corrupt/unreadable metadata warning even when PATH is configured.
	if strings.TrimSpace(rep.MetadataWarning) != "" {
		b.WriteString("  ")
		b.WriteString(p.warnMark())
		b.WriteString(" ")
		b.WriteString(p.outS(p.stWarn, p.t("cli.out.path.meta_warning", nil)+": "+redactSafeText(rep.MetadataWarning)))
		b.WriteString("\n")
	}
	if strings.TrimSpace(rep.PathGuidance) != "" {
		b.WriteString("  ")
		b.WriteString(p.outS(p.stMuted, "→ "+redactSafePath(rep.PathGuidance)))
		b.WriteString("\n")
	}
	for _, pp := range rep.PreservedPaths {
		b.WriteString("  ")
		b.WriteString(p.warnMark())
		b.WriteString(" ")
		b.WriteString(p.outS(p.stWarn, p.t("cli.out.uninstall.preserved", nil)+": "+redactSafePath(pp)))
		b.WriteString("\n")
	}
	for _, mf := range rep.ManualFollowups {
		b.WriteString("  ")
		b.WriteString(p.warnMark())
		b.WriteString(" ")
		b.WriteString(p.outS(p.stWarn, p.t("cli.out.path.followup", nil)+": "+redactSafeText(mf)))
		b.WriteString("\n")
	}

	p.writeOut(b.String())
}

// RenderInitDetect formats InitDetectReport using the exact shared strict
// host folding allowlist (isHostSafelyFoldable) used by doctor.
func (p *cliPresenter) RenderInitDetect(rep port.InitDetectReport) {
	var b strings.Builder

	hasWarn := !rep.OK || !rep.Config.GlobalValid || strings.TrimSpace(rep.Binary.MetadataWarning) != "" || strings.TrimSpace(rep.Binary.PublishLockWarning) != ""
	if hasWarn {
		b.WriteString(p.warnMark())
	} else {
		b.WriteString(p.okMark())
	}
	b.WriteString(" ")
	b.WriteString(p.outS(p.stBold, p.t("cli.out.init.detect_title", nil)))

	var summaryParts []string
	if rep.Binary.PathEffective || (rep.Binary.StableExists && rep.Binary.InPath && !rep.Binary.PathShadowed) {
		summaryParts = append(summaryParts, p.t("cli.out.init.binary_in_path", nil))
	} else {
		summaryParts = append(summaryParts, p.t("cli.out.init.binary_not_in_path", nil))
	}
	switch {
	case !rep.Config.GlobalValid:
		summaryParts = append(summaryParts, p.t("cli.out.init.config_invalid", nil))
	case rep.Config.GlobalExists:
		summaryParts = append(summaryParts, p.t("cli.out.init.config_valid", nil))
	default:
		summaryParts = append(summaryParts, p.t("cli.out.init.config_missing", nil))
	}
	b.WriteString("  ")
	b.WriteString(p.outS(p.stMuted, strings.Join(summaryParts, " · ")))
	b.WriteString("\n")

	if strings.TrimSpace(rep.Binary.MetadataWarning) != "" {
		b.WriteString("  ")
		b.WriteString(p.warnMark())
		b.WriteString(" ")
		b.WriteString(p.outS(p.stWarn, p.t("cli.out.path.meta_warning", nil)+": "+redactSafeText(rep.Binary.MetadataWarning)))
		b.WriteString("\n")
	}
	if strings.TrimSpace(rep.Binary.PublishLockWarning) != "" {
		b.WriteString("  ")
		b.WriteString(p.warnMark())
		b.WriteString(" ")
		b.WriteString(p.outS(p.stWarn, redactSafeText(rep.Binary.PublishLockWarning)))
		b.WriteString("\n")
	}
	if strings.TrimSpace(rep.Binary.PathGuidance) != "" {
		b.WriteString("  ")
		b.WriteString(p.outS(p.stMuted, "→ "+redactSafePath(rep.Binary.PathGuidance)))
		b.WriteString("\n")
	}
	if !rep.Config.GlobalValid && strings.TrimSpace(rep.Config.GlobalError) != "" {
		b.WriteString("  ")
		b.WriteString(p.critMark())
		b.WriteString(" ")
		b.WriteString(p.outS(p.stCrit, redactSafeText(rep.Config.GlobalError)))
		b.WriteString("\n")
	}

	var shown []port.InitHostCheck
	var foldedNames []string
	for _, h := range rep.Hosts {
		if !p.verbose && isHostSafelyFoldable(h.HostCheck, h.BackupExists) {
			foldedNames = append(foldedNames, p.hostLabel(h.Host))
			continue
		}
		shown = append(shown, h)
	}

	colW := 0
	for _, h := range shown {
		if w := displayWidth(p.hostLabel(h.Host)); w > colW {
			colW = w
		}
	}
	colW += 3

	for _, h := range shown {
		mark, desc, _ := p.describeDoctorHost(h.HostCheck)
		if h.ForeignOwner {
			hint := p.t("cli.out.init.foreign_hint", map[string]any{"Host": h.Host})
			desc += " " + p.outS(p.stMuted, "("+hint+")")
		}
		b.WriteString("  ")
		b.WriteString(mark)
		b.WriteString(" ")
		b.WriteString(padRightDisplay(p.hostLabel(h.Host), colW))
		b.WriteString(desc)
		b.WriteString("\n")
	}

	if len(foldedNames) > 0 {
		b.WriteString("  ")
		b.WriteString(p.dotMark())
		b.WriteString(" ")
		b.WriteString(p.outS(p.stMuted, p.t("cli.out.init.hosts_folded", map[string]any{
			"Hosts": strings.Join(foldedNames, p.formatListSep()),
		})))
		b.WriteString("\n")
	}

	p.writeOut(b.String())
}

// RenderInitApply formats InitApplyReport across stdout (summary, PATH warnings,
// foreign conflicts, host wiring results) and stderr (fatal errors & redacted skill warnings).
func (p *cliPresenter) RenderInitApply(rep port.InitApplyReport, svcErr error) {
	if svcErr != nil || !rep.OK {
		errMsg := strings.TrimSpace(rep.Error)
		if errMsg == "" && svcErr != nil {
			errMsg = svcErr.Error()
		}
		errMsg = redactSafeText(errMsg)
		var eb strings.Builder
		eb.WriteString(p.errS(p.stCrit, "✗ "+p.t("cli.out.init.apply_failed", nil)))
		if errMsg != "" {
			eb.WriteString(": ")
			eb.WriteString(errMsg)
		}
		eb.WriteString("\n")
		for _, ch := range rep.ConflictHosts {
			eb.WriteString("  ")
			eb.WriteString(p.errS(p.stWarn, "! "+p.hostLabel(ch)+": "+p.t("cli.out.doctor.host_foreign", nil)+" ("+p.t("cli.out.init.foreign_hint", map[string]any{"Host": ch})+")"))
			eb.WriteString("\n")
		}
		if rep.Binary.PathResult != nil && !rep.Binary.PathResult.OK {
			detail := redactSafeText(rep.Binary.PathResult.Error)
			if detail == "" {
				detail = p.updateReasonText(rep.Binary.PathResult.Reason)
			}
			eb.WriteString("  ")
			eb.WriteString(p.errS(p.stWarn, "! "+p.t("cli.out.init.path_warn", nil)+": "+detail))
			eb.WriteString("\n")
		}
		for _, h := range rep.Hosts {
			if h.SkillStatus == "error" || strings.TrimSpace(h.SkillError) != "" {
				eb.WriteString(p.errS(p.stWarn, "! "+p.t("cli.out.init.skill_warn", map[string]any{
					"Host":  p.hostLabel(h.Host),
					"Error": redactSafeText(h.SkillError),
				})))
				eb.WriteString("\n")
			}
		}
		p.writeErr(eb.String())
		return
	}

	var b strings.Builder
	b.WriteString(p.okMark())
	b.WriteString(" ")
	b.WriteString(p.outS(p.stBold, p.t("cli.out.init.apply_title", nil)))
	var parts []string
	if rep.Binary.Action != "" {
		parts = append(parts, p.updateReasonText(rep.Binary.Action))
	}
	if rep.ConfigAction != "" {
		parts = append(parts, p.updateReasonText(rep.ConfigAction))
	}
	if len(parts) > 0 {
		b.WriteString("  ")
		b.WriteString(p.outS(p.stMuted, strings.Join(parts, " · ")))
	}
	b.WriteString("\n")

	if rep.Binary.PathResult != nil && !rep.Binary.PathResult.OK {
		detail := redactSafeText(rep.Binary.PathResult.Error)
		if detail == "" {
			detail = p.updateReasonText(rep.Binary.PathResult.Reason)
		}
		b.WriteString("  ")
		b.WriteString(p.warnMark())
		b.WriteString(" ")
		line := p.t("cli.out.init.path_warn", nil)
		if detail != "" {
			line += ": " + detail
		}
		b.WriteString(p.outS(p.stWarn, line))
		b.WriteString("\n")
	}
	if strings.TrimSpace(rep.Binary.MetadataWarning) != "" {
		b.WriteString("  ")
		b.WriteString(p.warnMark())
		b.WriteString(" ")
		b.WriteString(p.outS(p.stWarn, p.t("cli.out.path.meta_warning", nil)+": "+redactSafeText(rep.Binary.MetadataWarning)))
		b.WriteString("\n")
	}

	var shown []port.InitHostResult
	var foldedNames []string
	for _, h := range rep.Hosts {
		if !p.verbose && h.Status == "skipped_not_detected" &&
			h.SkillStatus != "error" && h.SkillStatus != "foreign_preserved" && strings.TrimSpace(h.SkillError) == "" {
			foldedNames = append(foldedNames, p.hostLabel(h.Host))
			continue
		}
		shown = append(shown, h)
	}

	colW := 0
	for _, h := range shown {
		if w := displayWidth(p.hostLabel(h.Host)); w > colW {
			colW = w
		}
	}
	colW += 3

	for _, h := range shown {
		var mark, desc string
		switch h.Status {
		case "wired":
			mark = p.okMark()
			desc = p.t("cli.out.doctor.host_wired", nil)
			if p.verbose && h.SettingsPath != "" {
				desc += " " + p.outS(p.stMuted, "("+redactSafePath(h.SettingsPath)+")")
			}
		case "skipped_foreign", "conflict":
			mark = p.warnMark()
			desc = p.t("cli.out.doctor.host_foreign", nil) + " " + p.outS(p.stMuted, "("+p.t("cli.out.init.foreign_hint", map[string]any{"Host": h.Host})+")")
		case "failed":
			mark = p.critMark()
			desc = p.t("cli.out.status.failed", nil)
			if strings.TrimSpace(h.Message) != "" {
				desc += " (" + redactSafeText(h.Message) + ")"
			}
		case "skipped_not_detected":
			mark = p.skipMark()
			desc = p.t("cli.out.doctor.host_not_detected", nil)
		default:
			mark = p.skipMark()
			desc = p.t("cli.out.status.skipped", nil)
			if strings.TrimSpace(h.Message) != "" {
				desc += " (" + redactSafeText(h.Message) + ")"
			}
		}
		if h.SkillStatus == "foreign_preserved" {
			if h.Status != "failed" {
				mark = p.warnMark()
			}
			desc += " " + p.outS(p.stMuted, "(skill: "+p.updateReasonText("foreign_preserved")+")")
		}
		b.WriteString("  ")
		b.WriteString(mark)
		b.WriteString(" ")
		b.WriteString(padRightDisplay(p.hostLabel(h.Host), colW))
		b.WriteString(desc)
		b.WriteString("\n")
	}

	if len(foldedNames) > 0 {
		b.WriteString("  ")
		b.WriteString(p.dotMark())
		b.WriteString(" ")
		b.WriteString(p.outS(p.stMuted, p.t("cli.out.init.hosts_folded", map[string]any{
			"Hosts": strings.Join(foldedNames, p.formatListSep()),
		})))
		b.WriteString("\n")
	}

	if strings.TrimSpace(rep.Binary.PathGuidance) != "" {
		b.WriteString("  ")
		b.WriteString(p.outS(p.stMuted, "→ "+redactSafePath(rep.Binary.PathGuidance)))
		b.WriteString("\n")
	}

	p.writeOut(b.String())

	for _, h := range rep.Hosts {
		if h.SkillStatus == "error" || strings.TrimSpace(h.SkillError) != "" {
			p.writeErr(p.errS(p.stWarn, "! "+p.t("cli.out.init.skill_warn", map[string]any{
				"Host":  p.hostLabel(h.Host),
				"Error": redactSafeText(h.SkillError),
			})) + "\n")
		}
	}
}

// RenderWire formats WireResult. For Pi, it also displays RedactPathSensitive(res.Command)
// preserving non-sensitive path characters including trailing spaces; SkillStatus=="error"
// is redacted and emitted to stderr.
func (p *cliPresenter) RenderWire(res port.WireResult) {
	var b strings.Builder
	b.WriteString(p.okMark())
	b.WriteString(" ")
	b.WriteString(p.outS(p.stBold, p.t("cli.out.wire.wired", map[string]any{"Host": p.hostLabel(res.Host)})))
	if res.SettingsPath != "" {
		b.WriteString("  ")
		b.WriteString(p.outS(p.stMuted, "("+redactSafePath(res.SettingsPath)+")"))
	}
	b.WriteString("\n")
	if strings.EqualFold(strings.TrimSpace(res.Host), "pi") && res.Command != "" {
		b.WriteString("  ")
		b.WriteString(p.outS(p.stMuted, "→ "))
		b.WriteString(redactSafePath(res.Command))
		b.WriteString("\n")
	}
	p.writeOut(b.String())

	if res.SkillStatus == "error" {
		p.writeErr(p.errS(p.stWarn, "! "+p.t("cli.out.wire.skill_warn", map[string]any{
			"Host":  p.hostLabel(res.Host),
			"Error": redactSafeText(res.SkillError),
		})) + "\n")
	}
}

// RenderUnwire formats UnwireResult using three host-specific restore descriptions
// (Claude/Agy statusLine, Pi extension package, Codex configuration) and NEVER prints
// raw third-party RestoredCommand for any host.
func (p *cliPresenter) RenderUnwire(res port.UnwireResult) {
	var b strings.Builder
	b.WriteString(p.okMark())
	b.WriteString(" ")
	b.WriteString(p.outS(p.stBold, p.t("cli.out.wire.unwired", map[string]any{"Host": p.hostLabel(res.Host)})))
	if res.RestoredBackup {
		restoreKey := "cli.out.wire.restored_statusline"
		switch strings.ToLower(strings.TrimSpace(res.Host)) {
		case "pi":
			restoreKey = "cli.out.wire.restored_pi"
		case "codex":
			restoreKey = "cli.out.wire.restored_codex"
		}
		b.WriteString("  ")
		b.WriteString(p.outS(p.stMuted, p.t(restoreKey, nil)))
	} else if res.SettingsPath != "" {
		b.WriteString("  ")
		b.WriteString(p.outS(p.stMuted, "("+redactSafePath(res.SettingsPath)+")"))
	}
	b.WriteString("\n")
	p.writeOut(b.String())
}

// RenderSync formats SyncReport, distinguishing --target all vs --target pricing|quota,
// offline skip, and missing-target failures.
func (p *cliPresenter) RenderSync(rep port.SyncReport, target string) {
	t := strings.ToLower(strings.TrimSpace(target))
	if t == "" {
		t = "all"
	}

	if rep.Offline {
		var b strings.Builder
		b.WriteString(p.skipMark())
		b.WriteString(" ")
		b.WriteString(p.outS(p.stMuted, p.t("cli.out.sync.offline", nil)))
		if r := strings.TrimSpace(rep.Pricing.Reason); r != "" && r != "offline" {
			b.WriteString("  ")
			b.WriteString(p.outS(p.stMuted, "("+redactSafeText(r)+")"))
		}
		b.WriteString("\n")
		p.writeOut(b.String())
		return
	}

	var b strings.Builder
	if rep.OK {
		b.WriteString(p.okMark())
		b.WriteString(" ")
		b.WriteString(p.outS(p.stBold, p.t("cli.out.sync.title", nil)))
	} else {
		b.WriteString(p.critMark())
		b.WriteString(" ")
		b.WriteString(p.outS(p.stCrit, p.t("cli.out.sync.failed", nil)))
	}
	b.WriteString("\n")

	lblPricing := p.t("cli.out.sync.pricing", nil)
	lblQuota := p.t("cli.out.sync.quota", nil)
	colW := displayWidth(lblPricing)
	if w := displayWidth(lblQuota); w > colW {
		colW = w
	}
	colW += 3

	if t == "all" || t == "pricing" {
		var mark, desc string
		switch rep.Pricing.Status {
		case "updated", "cached":
			mark = p.okMark()
			desc = p.t("cli.out.status.updated", nil)
			if rep.Pricing.Models > 0 {
				desc += " " + p.outS(p.stMuted, "("+p.t("cli.out.sync.models_count", map[string]any{"Count": rep.Pricing.Models})+")")
			}
		case "failed":
			mark = p.critMark()
			desc = p.t("cli.out.status.failed", nil)
			detail := redactSafeText(rep.Pricing.Error)
			if detail == "" {
				detail = p.updateReasonText(rep.Pricing.Reason)
			}
			if detail != "" {
				desc += " " + p.outS(p.stMuted, "("+detail+")")
			}
		default:
			mark = p.skipMark()
			desc = p.t("cli.out.status.skipped", nil)
			if r := p.updateReasonText(rep.Pricing.Reason); r != "" {
				desc += " " + p.outS(p.stMuted, "("+r+")")
			}
		}
		b.WriteString("  ")
		b.WriteString(mark)
		b.WriteString(" ")
		b.WriteString(padRightDisplay(lblPricing, colW))
		b.WriteString(desc)
		b.WriteString("\n")
	}

	if t == "all" || t == "quota" {
		quotaFailed := rep.Quota.Status == "failed" || (t == "quota" && (!rep.OK || rep.Quota.Reason == "agy_not_installed"))
		var mark, desc string
		switch {
		case quotaFailed:
			mark = p.critMark()
			desc = p.t("cli.out.status.failed", nil)
			detail := redactSafeText(rep.Quota.Error)
			if detail == "" {
				if rep.Quota.Reason == "agy_not_installed" {
					detail = p.hostLabel("agy") + ": " + p.updateReasonText("not_installed")
				} else {
					detail = p.updateReasonText(rep.Quota.Reason)
				}
			}
			if detail != "" {
				desc += " " + p.outS(p.stMuted, "("+detail+")")
			}
		case rep.Quota.Status == "updated" || rep.Quota.Status == "cached":
			mark = p.okMark()
			desc = p.t("cli.out.status.updated", nil)
			if rep.Quota.Buckets > 0 {
				desc += " " + p.outS(p.stMuted, fmt.Sprintf("(%d)", rep.Quota.Buckets))
			}
		default:
			mark = p.skipMark()
			desc = p.t("cli.out.status.skipped", nil)
			detail := ""
			if rep.Quota.Reason == "agy_not_installed" {
				detail = p.hostLabel("agy") + ": " + p.updateReasonText("not_installed")
			} else {
				detail = p.updateReasonText(rep.Quota.Reason)
			}
			if detail != "" {
				desc += " " + p.outS(p.stMuted, "("+detail+")")
			}
		}
		b.WriteString("  ")
		b.WriteString(mark)
		b.WriteString(" ")
		b.WriteString(padRightDisplay(lblQuota, colW))
		b.WriteString(desc)
		b.WriteString("\n")
	}

	p.writeOut(b.String())
}

func (p *cliPresenter) uninstallStepLabel(id, target string) string {
	switch {
	case strings.HasPrefix(id, "host."):
		h := target
		if h == "" {
			h = strings.TrimPrefix(id, "host.")
		}
		return p.t("cli.out.uninstall.step.host", map[string]any{"Host": p.hostLabel(h)})
	case id == "daemon.shutdown":
		return p.t("cli.out.uninstall.step.daemon", nil)
	case strings.HasPrefix(id, "purge."):
		pt := target
		if pt == "" {
			pt = strings.TrimPrefix(id, "purge.")
		}
		if lbl, ok := p.tryT("cli.out.uninstall.target."+pt, nil); ok {
			return lbl
		}
		return redactSafeText(pt)
	default:
		return redactSafeText(id)
	}
}

// RenderUninstallPlan dynamically renders all steps in plan.Steps (covering all 5
// applicable destructive purge targets: cache, pi_package, config, data_residuals, binary),
// plus BlockingReasons, HasUnfinishedJournal, RequiresConfirmPurge, and ManualFollowups.
func (p *cliPresenter) RenderUninstallPlan(plan port.UninstallPlan) {
	var b strings.Builder

	b.WriteString(p.outS(p.stBold, p.t("cli.out.uninstall.plan_title", nil)))
	b.WriteString("  ")
	b.WriteString(p.outS(p.stMuted, "("+p.t("cli.out.uninstall.plan_readonly", nil)+")"))
	b.WriteString("\n")

	if plan.HasUnfinishedJournal {
		b.WriteString("  ")
		b.WriteString(p.warnMark())
		b.WriteString(" ")
		line := p.t("cli.out.uninstall.unfinished_journal", nil)
		if plan.JournalSummary != nil && strings.TrimSpace(plan.JournalSummary.RunID) != "" {
			line += " (runId: " + redactSafeText(plan.JournalSummary.RunID) + ")"
		}
		b.WriteString(p.outS(p.stWarn, line))
		b.WriteString("\n")
	}

	phaseA := p.t("cli.out.uninstall.phase_a", nil)
	phaseB := p.t("cli.out.uninstall.phase_b", nil)
	phaseW := displayWidth(phaseA)
	if w := displayWidth(phaseB); w > phaseW {
		phaseW = w
	}
	phaseW += 2

	for _, st := range plan.Steps {
		phaseText := phaseA
		phaseStyle := p.stAccent
		if st.Phase == "phase_b" {
			phaseText = phaseB
			phaseStyle = p.stWarn
		}
		b.WriteString("  ")
		b.WriteString(p.outS(phaseStyle, padRightDisplay(phaseText, phaseW)))
		b.WriteString(p.uninstallStepLabel(st.ID, st.Target))
		if p.verbose && len(st.AffectedPaths) > 0 {
			safePaths := make([]string, 0, len(st.AffectedPaths))
			for _, ap := range st.AffectedPaths {
				if s := redactSafePath(ap); s != "" {
					safePaths = append(safePaths, s)
				}
			}
			if len(safePaths) > 0 {
				b.WriteString(" ")
				b.WriteString(p.outS(p.stMuted, "("+strings.Join(safePaths, p.formatListSep())+")"))
			}
		}
		b.WriteString("\n")
		if strings.TrimSpace(st.ForeignWarning) != "" {
			b.WriteString("    ")
			b.WriteString(p.warnMark())
			b.WriteString(" ")
			b.WriteString(p.outS(p.stWarn, redactSafeText(st.ForeignWarning)))
			b.WriteString("\n")
		}
		if strings.TrimSpace(st.ManualNote) != "" {
			b.WriteString("    ")
			b.WriteString(p.warnMark())
			b.WriteString(" ")
			b.WriteString(p.outS(p.stWarn, redactSafeText(st.ManualNote)))
			b.WriteString("\n")
		}
	}

	for _, reason := range plan.BlockingReasons {
		b.WriteString("  ")
		b.WriteString(p.critMark())
		b.WriteString(" ")
		b.WriteString(p.outS(p.stCrit, p.t("cli.out.uninstall.blocked", nil)+": "+redactSafeText(reason)))
		b.WriteString("\n")
	}
	if plan.RequiresConfirmPurge {
		b.WriteString("  ")
		b.WriteString(p.warnMark())
		b.WriteString(" ")
		b.WriteString(p.outS(p.stWarn, p.t("cli.out.uninstall.confirm_required", nil)))
		b.WriteString("\n")
	}
	for _, note := range plan.ManualFollowups {
		b.WriteString("  ")
		b.WriteString(p.warnMark())
		b.WriteString(" ")
		b.WriteString(p.outS(p.stWarn, p.t("cli.out.path.followup", nil)+": "+redactSafeText(note)))
		b.WriteString("\n")
	}

	p.writeOut(b.String())
}

// RenderUninstallApply formats UninstallReport using the strict positive folding allowlist
// (isUninstallStepBenignSkipped) and always preserves PreservedPaths, ManualActionRequired,
// ManualFollowups, and all non-benign statuses.
func (p *cliPresenter) RenderUninstallApply(rep port.UninstallReport, svcErr error) {
	isFailed := !rep.OK || svcErr != nil
	styleFn := func(st lipgloss.Style, s string) string {
		if isFailed {
			return p.errS(st, s)
		}
		return p.outS(st, s)
	}

	var shown []port.UninstallStepResult
	foldedCount := 0
	for _, st := range rep.Steps {
		if !p.verbose && isUninstallStepBenignSkipped(st) {
			foldedCount++
			continue
		}
		shown = append(shown, st)
	}

	var b strings.Builder
	if isFailed {
		errMsg := strings.TrimSpace(rep.Error)
		if errMsg == "" && svcErr != nil {
			errMsg = svcErr.Error()
		}
		errMsg = redactSafeText(errMsg)
		b.WriteString(styleFn(p.stCrit, "✗ "+p.t("cli.out.uninstall.apply_failed", nil)))
		if errMsg != "" {
			b.WriteString(": ")
			b.WriteString(errMsg)
		}
		if strings.TrimSpace(rep.RunID) != "" {
			b.WriteString("  ")
			b.WriteString(styleFn(p.stMuted, "(runId: "+redactSafeText(rep.RunID)+")"))
		}
		b.WriteString("\n")
	} else {
		if rep.ManualActionRequired {
			b.WriteString(styleFn(p.stWarn, "!"))
			b.WriteString(" ")
			b.WriteString(styleFn(p.stBold, p.t("cli.out.uninstall.apply_manual", nil)))
		} else {
			b.WriteString(styleFn(p.stOK, "✓"))
			b.WriteString(" ")
			b.WriteString(styleFn(p.stBold, p.t("cli.out.uninstall.apply_done", nil)))
		}
		if strings.TrimSpace(rep.RunID) != "" {
			b.WriteString("  ")
			b.WriteString(styleFn(p.stMuted, "(runId: "+redactSafeText(rep.RunID)+")"))
		}
		b.WriteString("\n")
	}

	colW := 0
	labels := make([]string, len(shown))
	for i, st := range shown {
		labels[i] = p.uninstallStepLabel(st.ID, st.Target)
		if w := displayWidth(labels[i]); w > colW {
			colW = w
		}
	}
	colW += 3

	for i, st := range shown {
		var mark string
		switch st.Status {
		case "done":
			mark = styleFn(p.stOK, "✓")
		case "failed", "blocked_by_prior_failure":
			mark = styleFn(p.stCrit, "✗")
		case "skipped":
			if isUninstallStepBenignSkipped(st) {
				mark = styleFn(p.stMuted, "–")
			} else {
				mark = styleFn(p.stWarn, "!")
			}
		default: // partial_foreign_preserved, manual_required, etc.
			mark = styleFn(p.stWarn, "!")
		}

		statusText := st.Status
		switch st.Status {
		case "done":
			statusText = p.t("cli.out.status.ok", nil)
		case "skipped":
			statusText = p.t("cli.out.status.skipped", nil)
		case "failed":
			statusText = p.t("cli.out.status.failed", nil)
		}
		if msg := strings.TrimSpace(st.Message); msg != "" {
			statusText += " (" + redactSafeText(msg) + ")"
		}

		b.WriteString("  ")
		b.WriteString(mark)
		b.WriteString(" ")
		b.WriteString(padRightDisplay(labels[i], colW))
		b.WriteString(statusText)
		b.WriteString("\n")

		for _, pp := range st.PreservedPaths {
			b.WriteString("    ")
			b.WriteString(styleFn(p.stWarn, "! "+p.t("cli.out.uninstall.preserved", nil)+": "+redactSafePath(pp)))
			b.WriteString("\n")
		}
	}

	if !p.verbose && foldedCount > 0 {
		b.WriteString("  ")
		b.WriteString(styleFn(p.stMuted, "· "+p.t("cli.out.uninstall.folded", map[string]any{"Count": foldedCount})))
		b.WriteString("\n")
	}

	for _, note := range rep.ManualFollowups {
		b.WriteString("  ")
		b.WriteString(styleFn(p.stWarn, "! "+p.t("cli.out.path.followup", nil)+": "+redactSafeText(note)))
		b.WriteString("\n")
	}

	if isFailed {
		p.writeErr(b.String())
	} else {
		p.writeOut(b.String())
	}
}
