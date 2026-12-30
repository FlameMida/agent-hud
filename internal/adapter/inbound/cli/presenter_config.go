package cli

import (
	"strings"

	"github.com/FlameMida/agent-hud/internal/port"
)

func (p *cliPresenter) configScopeLabel(scope string) string {
	if strings.EqualFold(strings.TrimSpace(scope), "project") {
		return p.t("cli.out.config.scope_project", nil)
	}
	return p.t("cli.out.config.scope_global", nil)
}

// RenderConfigInspect formats port.ConfigInspectReport for human CLI output.
func (p *cliPresenter) RenderConfigInspect(rep port.ConfigInspectReport) {
	var b strings.Builder

	scopeLbl := p.configScopeLabel(rep.Scope)
	b.WriteString(p.outS(p.stBold, scopeLbl))
	b.WriteString("  ")
	switch {
	case !rep.Exists:
		b.WriteString(p.dotMark())
		b.WriteString(" ")
		b.WriteString(p.outS(p.stMuted, p.t("cli.out.config.missing", nil)))
	case rep.Valid:
		b.WriteString(p.okMark())
		b.WriteString(" ")
		b.WriteString(p.outS(p.stOK, p.t("cli.out.config.valid", nil)))
	default:
		b.WriteString(p.critMark())
		b.WriteString(" ")
		b.WriteString(p.outS(p.stCrit, p.t("cli.out.config.invalid", nil)))
	}
	b.WriteString("\n")

	lblPath := p.t("cli.out.config.path", nil)
	lblUndo := p.t("cli.out.config.undo", nil)
	lblSHA := p.t("cli.out.config.sha256", nil)
	colW := 0
	for _, lbl := range []string{lblPath, lblUndo, lblSHA} {
		if w := displayWidth(lbl); w > colW {
			colW = w
		}
	}
	colW += 2

	if rep.Path != "" {
		b.WriteString("  ")
		b.WriteString(p.outS(p.stMuted, padRightDisplay(lblPath, colW)))
		b.WriteString(redactSafePath(rep.Path))
		b.WriteString("\n")
	}

	undoText := p.t("cli.out.config.undo_none", nil)
	if rep.HasUndo {
		undoText = p.t("cli.out.config.undo_available", nil)
	}
	b.WriteString("  ")
	b.WriteString(p.outS(p.stMuted, padRightDisplay(lblUndo, colW)))
	b.WriteString(undoText)
	b.WriteString("\n")

	if strings.TrimSpace(rep.RawSHA256) != "" {
		shaVal := p.shortSHA(rep.RawSHA256)
		if p.verbose {
			shaVal = strings.TrimSpace(rep.RawSHA256)
		}
		b.WriteString("  ")
		b.WriteString(p.outS(p.stMuted, padRightDisplay(lblSHA, colW)))
		b.WriteString(shaVal)
		b.WriteString("\n")
	}

	for _, w := range rep.SecurityWarnings {
		b.WriteString("  ")
		b.WriteString(p.warnMark())
		b.WriteString(" ")
		b.WriteString(p.outS(p.stWarn, p.t("doctor.security_blocked", map[string]any{"Key": redactSafeText(w.BlockedKey)})))
		b.WriteString("\n")
	}

	p.writeOut(b.String())
}

// RenderConfigApply formats port.ConfigPatchResult, explicitly distinguishing
// DryRun==true (not written), Changed==false (no changes), and Changed==true (written).
func (p *cliPresenter) RenderConfigApply(res port.ConfigPatchResult) {
	var b strings.Builder
	scopeLbl := p.configScopeLabel(res.Scope)

	switch {
	case res.DryRun:
		b.WriteString(p.outS(p.stAccent, "·"))
		b.WriteString(" ")
		b.WriteString(p.outS(p.stBold, p.t("cli.out.config.dry_run", nil)))
		if !res.Changed {
			b.WriteString("  ")
			b.WriteString(p.outS(p.stMuted, p.t("cli.out.config.no_changes", nil)))
		}
		if res.Path != "" {
			b.WriteString("  ")
			b.WriteString(p.outS(p.stMuted, "("+redactSafePath(res.Path)+")"))
		}
	case !res.Changed:
		b.WriteString(p.dotMark())
		b.WriteString(" ")
		b.WriteString(p.outS(p.stBold, scopeLbl))
		b.WriteString("  ")
		b.WriteString(p.outS(p.stMuted, p.t("cli.out.config.no_changes", nil)))
		if res.Path != "" {
			b.WriteString("  ")
			b.WriteString(p.outS(p.stMuted, "("+redactSafePath(res.Path)+")"))
		}
	default:
		b.WriteString(p.okMark())
		b.WriteString(" ")
		b.WriteString(p.outS(p.stBold, p.t("cli.out.config.updated", map[string]any{"Scope": scopeLbl})))
		if res.Path != "" {
			b.WriteString("  ")
			b.WriteString(p.outS(p.stMuted, "("+redactSafePath(res.Path)+")"))
		}
	}
	b.WriteString("\n")

	if p.verbose {
		if len(res.ChangedKeys) > 0 {
			safeChanged := make([]string, 0, len(res.ChangedKeys))
			for _, k := range res.ChangedKeys {
				safeChanged = append(safeChanged, redactSafeText(k))
			}
			b.WriteString("  ")
			b.WriteString(p.outS(p.stMuted, "+ "+strings.Join(safeChanged, p.formatListSep())))
			b.WriteString("\n")
		}
		if len(res.RemovedKeys) > 0 {
			safeRemoved := make([]string, 0, len(res.RemovedKeys))
			for _, k := range res.RemovedKeys {
				safeRemoved = append(safeRemoved, redactSafeText(k))
			}
			b.WriteString("  ")
			b.WriteString(p.outS(p.stMuted, "- "+strings.Join(safeRemoved, p.formatListSep())))
			b.WriteString("\n")
		}
	}

	for _, w := range res.SecurityWarnings {
		b.WriteString("  ")
		b.WriteString(p.warnMark())
		b.WriteString(" ")
		b.WriteString(p.outS(p.stWarn, p.t("doctor.security_blocked", map[string]any{"Key": redactSafeText(w.BlockedKey)})))
		b.WriteString("\n")
	}

	p.writeOut(b.String())
}

// RenderConfigThemes formats port.ThemeCatalogReport with real theme names and model colors.
func (p *cliPresenter) RenderConfigThemes(rep port.ThemeCatalogReport) {
	var b strings.Builder
	maxW := 0
	for _, t := range rep.Themes {
		if w := displayWidth(t.Name); w > maxW {
			maxW = w
		}
	}
	colW := maxW + 2

	for _, t := range rep.Themes {
		var meta []string
		if t.Capsule {
			meta = append(meta, p.t("cli.out.config.theme_capsule", nil))
		}
		if strings.TrimSpace(t.Colors.Model) != "" {
			meta = append(meta, p.t("cli.out.config.theme_model_color", map[string]any{"Color": strings.TrimSpace(t.Colors.Model)}))
		}
		b.WriteString("  ")
		b.WriteString(p.outS(p.stCyan, padRightDisplay(t.Name, colW)))
		if len(meta) > 0 {
			b.WriteString(p.outS(p.stMuted, strings.Join(meta, " · ")))
		}
		b.WriteString("\n")
	}

	p.writeOut(b.String())
}

// RenderConfigUndo prints concise localized confirmation for `agent-hud config undo`.
func (p *cliPresenter) RenderConfigUndo(project bool, path string) {
	scope := "global"
	if project {
		scope = "project"
	}
	var b strings.Builder
	b.WriteString(p.okMark())
	b.WriteString(" ")
	b.WriteString(p.outS(p.stBold, p.t("cli.out.config.undone", map[string]any{"Scope": p.configScopeLabel(scope)})))
	if p.verbose && path != "" {
		b.WriteString("  ")
		b.WriteString(p.outS(p.stMuted, "("+redactSafePath(path)+")"))
	}
	b.WriteString("\n")
	p.writeOut(b.String())
}

// RenderConfigReset prints concise localized confirmation for `agent-hud config reset`.
func (p *cliPresenter) RenderConfigReset(project bool, path string) {
	scope := "global"
	if project {
		scope = "project"
	}
	var b strings.Builder
	b.WriteString(p.okMark())
	b.WriteString(" ")
	b.WriteString(p.outS(p.stBold, p.t("cli.out.config.reset", map[string]any{"Scope": p.configScopeLabel(scope)})))
	if p.verbose && path != "" {
		b.WriteString("  ")
		b.WriteString(p.outS(p.stMuted, "("+redactSafePath(path)+")"))
	}
	b.WriteString("\n")
	p.writeOut(b.String())
}
