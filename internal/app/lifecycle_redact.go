package app

import (
	"strings"

	"github.com/FlameMida/agent-hud/internal/domain/config"
	"github.com/FlameMida/agent-hud/internal/domain/layout"
	"github.com/FlameMida/agent-hud/internal/port"
)

func redactPathStr(raw string) string {
	if raw == "" {
		return ""
	}
	d, _ := layout.RedactPathSensitive(raw)
	return d
}

func redactStringSliceText(in []string) []string {
	if len(in) == 0 {
		return []string{}
	}
	out := make([]string, len(in))
	for i, s := range in {
		out[i] = layout.RedactText(s)
	}
	return out
}

func redactStringSlicePath(in []string) []string {
	if len(in) == 0 {
		return []string{}
	}
	out := make([]string, len(in))
	for i, s := range in {
		out[i] = redactPathStr(s)
	}
	return out
}

func redactStringMapPath(in map[string]string) map[string]string {
	if in == nil {
		return map[string]string{}
	}
	out := make(map[string]string, len(in))
	for k, v := range in {
		out[k] = redactPathStr(v)
	}
	return out
}

func copyStringSliceNonNil(in []string) []string {
	if len(in) == 0 {
		return []string{}
	}
	out := make([]string, len(in))
	copy(out, in)
	return out
}

func redactMetricDisplay(spec config.MetricDisplaySpec) config.MetricDisplaySpec {
	spec.BarFilled = layout.MaskSecretsPreserveWhitespace(spec.BarFilled)
	spec.BarEmpty = layout.MaskSecretsPreserveWhitespace(spec.BarEmpty)
	return spec
}

// RedactProfileForOutput returns a deep-copied, display-redacted projection of p without mutating p.
// Format-sensitive fields (theme.separator, metrics.*.barFilled/barEmpty, customSegments.*.label)
// use whitespace-preserving SGR-aware masking; free-text command fields use RedactText without width truncation.
func RedactProfileForOutput(p config.Profile) config.Profile {
	out := config.CloneProfile(p)
	out.Schema = redactPathStr(out.Schema)
	out.Locale = layout.RedactText(out.Locale)
	out.HUDLocale = layout.RedactText(out.HUDLocale)
	out.Theme.Separator = layout.MaskSecretsPreserveWhitespace(out.Theme.Separator)
	out.Layout.Rows = redactRowSpecs(out.Layout.Rows)
	out.Layout.Narrow.Rows = redactRowSpecs(out.Layout.Narrow.Rows)
	if len(out.Layout.Narrow.HideSegments) > 0 {
		out.Layout.Narrow.HideSegments = redactStringSliceText(out.Layout.Narrow.HideSegments)
	}
	out.Metrics.Default = redactMetricDisplay(out.Metrics.Default)
	if len(out.Metrics.Modules) > 0 {
		mods := make(map[string]config.MetricDisplaySpec, len(out.Metrics.Modules))
		for k, v := range out.Metrics.Modules {
			mods[layout.RedactText(k)] = redactMetricDisplay(v)
		}
		out.Metrics.Modules = mods
	}
	if len(out.Pricing.Overrides) > 0 {
		ovs := make(map[string]config.PricingOverrideSpec, len(out.Pricing.Overrides))
		for k, v := range out.Pricing.Overrides {
			ovs[layout.RedactText(k)] = v
		}
		out.Pricing.Overrides = ovs
	}
	if len(out.Pricing.ChannelMultipliers) > 0 {
		cms := make(map[string]float64, len(out.Pricing.ChannelMultipliers))
		for k, v := range out.Pricing.ChannelMultipliers {
			cms[layout.RedactText(k)] = v
		}
		out.Pricing.ChannelMultipliers = cms
	}
	if len(out.CustomSegments) > 0 {
		segs := make(map[string]config.CustomSegmentSpec, len(out.CustomSegments))
		for k, seg := range out.CustomSegments {
			seg.Command = layout.RedactText(seg.Command)
			seg.Label = layout.MaskSecretsPreserveWhitespace(seg.Label)
			segs[layout.RedactText(k)] = seg
		}
		out.CustomSegments = segs
	}
	if len(out.HostOverrides) > 0 {
		ovs := make(map[string]*config.Profile, len(out.HostOverrides))
		for k, ov := range out.HostOverrides {
			rk := layout.RedactText(k)
			if ov == nil {
				ovs[rk] = nil
				continue
			}
			c := RedactProfileForOutput(*ov)
			ovs[rk] = &c
		}
		out.HostOverrides = ovs
	}
	return out
}

func redactRowSpecs(rows []config.RowSpec) []config.RowSpec {
	if len(rows) == 0 {
		return rows
	}
	out := make([]config.RowSpec, len(rows))
	for i, r := range rows {
		if len(r.Left) > 0 {
			r.Left = redactStringSliceText(r.Left)
		}
		if len(r.Right) > 0 {
			r.Right = redactStringSliceText(r.Right)
		}
		out[i] = r
	}
	return out
}

func isWhitespaceSensitiveConfigKey(key string) bool {
	switch strings.ToLower(key) {
	case "separator", "barfilled", "barempty", "label":
		return true
	default:
		return false
	}
}

func redactRawValue(key string, v any) any {
	switch val := v.(type) {
	case string:
		if isWhitespaceSensitiveConfigKey(key) {
			return layout.MaskSecretsPreserveWhitespace(val)
		}
		if key == "$schema" {
			return redactPathStr(val)
		}
		return layout.RedactText(val)
	case map[string]any:
		out := make(map[string]any, len(val))
		for k, child := range val {
			out[layout.RedactText(k)] = redactRawValue(k, child)
		}
		return out
	case []any:
		out := make([]any, len(val))
		for i, child := range val {
			out[i] = redactRawValue("", child)
		}
		return out
	default:
		return v
	}
}

// RedactRawMapForOutput returns a recursively redacted copy of a raw sparse configuration map.
func RedactRawMapForOutput(m map[string]any) map[string]any {
	if m == nil {
		return nil
	}
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[layout.RedactText(k)] = redactRawValue(k, v)
	}
	return out
}

// RedactPathConfigReport returns a display-redacted projection of a PathConfigReport with non-nil public slices.
func RedactPathConfigReport(r port.PathConfigReport) port.PathConfigReport {
	out := r
	out.Reason = layout.RedactText(r.Reason)
	out.Error = layout.RedactText(r.Error)
	out.GOOS = layout.RedactText(r.GOOS)
	out.Shell = layout.RedactText(r.Shell)
	out.StablePath = redactPathStr(r.StablePath)
	out.SymlinkPath = redactPathStr(r.SymlinkPath)
	out.RCFiles = redactStringSlicePath(r.RCFiles)
	out.WindowsUserPath = redactPathStr(r.WindowsUserPath)
	out.PathGuidance = redactPathStr(r.PathGuidance)
	out.PreservedPaths = redactStringSlicePath(r.PreservedPaths)
	out.ManualFollowups = redactStringSliceText(r.ManualFollowups)
	out.MetadataWarning = layout.RedactText(r.MetadataWarning)
	return out
}

// RedactBinaryStatus returns a display-redacted projection of a BinaryStatus snapshot.
func RedactBinaryStatus(s port.BinaryStatus) port.BinaryStatus {
	s.Version = layout.RedactText(s.Version)
	s.CurrentPath = redactPathStr(s.CurrentPath)
	s.StablePath = redactPathStr(s.StablePath)
	s.PathResolved = redactPathStr(s.PathResolved)
	s.ManagedSymlinkPath = redactPathStr(s.ManagedSymlinkPath)
	s.PathConfigTargets = redactStringSlicePath(s.PathConfigTargets)
	s.PublishLockWarning = layout.RedactText(s.PublishLockWarning)
	s.MetadataWarning = layout.RedactText(s.MetadataWarning)
	s.Shell = layout.RedactText(s.Shell)
	s.PathGuidance = redactPathStr(s.PathGuidance)
	return s
}

func redactBinaryInstallResult(r port.BinaryInstallResult) port.BinaryInstallResult {
	r.Reason = layout.RedactText(r.Reason)
	r.SourcePath = redactPathStr(r.SourcePath)
	r.TargetPath = redactPathStr(r.TargetPath)
	r.WiredBinaryPath = redactPathStr(r.WiredBinaryPath)
	if r.PathResult != nil {
		pr := RedactPathConfigReport(*r.PathResult)
		r.PathResult = &pr
	}
	r.BinaryStatus = RedactBinaryStatus(r.BinaryStatus)
	return r
}

func redactHostCheck(h port.HostCheck) port.HostCheck {
	h.SettingsPath = redactPathStr(h.SettingsPath)
	if h.Host == "pi" {
		h.Command = redactPathStr(h.Command)
	} else {
		h.Command = layout.RedactText(h.Command)
	}
	h.HooksPath = redactPathStr(h.HooksPath)
	h.SkillPath = redactPathStr(h.SkillPath)
	h.SkillError = layout.RedactText(h.SkillError)
	h.StatusMessage = layout.RedactText(h.StatusMessage)
	return h
}

func redactSecurityWarnings(in []config.SecurityWarning) []config.SecurityWarning {
	if len(in) == 0 {
		return []config.SecurityWarning{}
	}
	out := make([]config.SecurityWarning, len(in))
	for i, w := range in {
		out[i] = config.SecurityWarning{
			SourcePath: redactPathStr(w.SourcePath),
			BlockedKey: layout.RedactText(w.BlockedKey),
			Reason:     layout.RedactText(w.Reason),
		}
	}
	return out
}

// RedactDoctorReport returns a display-redacted projection of a DoctorReport with non-nil public slices.
func RedactDoctorReport(r port.DoctorReport) port.DoctorReport {
	out := r
	out.BinaryVersion = layout.RedactText(r.BinaryVersion)
	if r.Binary != nil {
		b := RedactBinaryStatus(*r.Binary)
		out.Binary = &b
	}
	if r.Update != nil {
		u := RedactUpdateCheck(*r.Update)
		out.Update = &u
	}
	if len(r.Hosts) == 0 {
		out.Hosts = []port.HostCheck{}
	} else {
		out.Hosts = make([]port.HostCheck, len(r.Hosts))
		for i, h := range r.Hosts {
			out.Hosts[i] = redactHostCheck(h)
		}
	}
	if r.Daemon != nil {
		d := *r.Daemon
		d.SocketPath = redactPathStr(d.SocketPath)
		d.Version = layout.RedactText(d.Version)
		d.Warning = layout.RedactText(d.Warning)
		out.Daemon = &d
	}
	out.ConfigError = layout.RedactText(r.ConfigError)
	out.SecurityWarnings = redactSecurityWarnings(r.SecurityWarnings)
	return out
}

// RedactRepairReport returns a display-redacted projection of a RepairReport with non-nil public slices.
func RedactRepairReport(r port.RepairReport) port.RepairReport {
	out := r
	if len(r.Actions) == 0 {
		out.Actions = []port.RepairAction{}
	} else {
		out.Actions = make([]port.RepairAction, len(r.Actions))
		for i, a := range r.Actions {
			a.Target = layout.RedactText(a.Target)
			a.Message = layout.RedactText(a.Message)
			out.Actions[i] = a
		}
	}
	out.PostReport = RedactDoctorReport(r.PostReport)
	return out
}

// RedactInitDetectReport returns a display-redacted projection of an InitDetectReport with non-nil public slices.
func RedactInitDetectReport(r port.InitDetectReport) port.InitDetectReport {
	out := r
	out.Binary = RedactBinaryStatus(r.Binary)
	out.Config.GlobalPath = redactPathStr(r.Config.GlobalPath)
	out.Config.GlobalError = layout.RedactText(r.Config.GlobalError)
	out.Config.EffectiveLocale = layout.RedactText(r.Config.EffectiveLocale)
	if len(r.Hosts) == 0 {
		out.Hosts = []port.InitHostCheck{}
	} else {
		out.Hosts = make([]port.InitHostCheck, len(r.Hosts))
		for i, h := range r.Hosts {
			h.HostCheck = redactHostCheck(h.HostCheck)
			out.Hosts[i] = h
		}
	}
	out.Themes = copyStringSliceNonNil(r.Themes)
	out.Presets = copyStringSliceNonNil(r.Presets)
	out.Locales = copyStringSliceNonNil(r.Locales)
	out.PathStyles = copyStringSliceNonNil(r.PathStyles)
	return out
}

// RedactInitApplyReport returns a display-redacted projection of an InitApplyReport with non-nil public slices.
func RedactInitApplyReport(r port.InitApplyReport) port.InitApplyReport {
	out := r
	out.Error = layout.RedactText(r.Error)
	out.ConflictHosts = copyStringSliceNonNil(r.ConflictHosts)
	out.Binary = redactBinaryInstallResult(r.Binary)
	out.ConfigPath = redactPathStr(r.ConfigPath)
	if len(r.Hosts) == 0 {
		out.Hosts = []port.InitHostResult{}
	} else {
		out.Hosts = make([]port.InitHostResult, len(r.Hosts))
		for i, h := range r.Hosts {
			h.SettingsPath = redactPathStr(h.SettingsPath)
			h.Command = layout.RedactText(h.Command)
			h.BackupPath = redactPathStr(h.BackupPath)
			h.SkillPath = redactPathStr(h.SkillPath)
			h.SkillError = layout.RedactText(h.SkillError)
			h.Message = layout.RedactText(h.Message)
			out.Hosts[i] = h
		}
	}
	if r.PostCheck != nil {
		pc := *r.PostCheck
		out.PostCheck = &pc
	}
	return out
}

func redactHostDependencySnapshot(d port.HostDependencySnapshot) port.HostDependencySnapshot {
	d.ProbeError = layout.RedactText(d.ProbeError)
	d.SettingsPath = redactPathStr(d.SettingsPath)
	d.ResolvedSettingsTarget = redactPathStr(d.ResolvedSettingsTarget)
	d.HooksPath = redactPathStr(d.HooksPath)
	d.ResolvedHooksTarget = redactPathStr(d.ResolvedHooksTarget)
	d.SkillPath = redactPathStr(d.SkillPath)
	d.PrimarySlotCommand = layout.RedactText(d.PrimarySlotCommand)
	d.BoundBinaryPaths = redactStringSlicePath(d.BoundBinaryPaths)
	d.ActiveArtifacts = redactStringSliceText(d.ActiveArtifacts)
	d.PendingRestoreDigests = copyStringSliceNonNil(d.PendingRestoreDigests)
	d.ObservedPackageDigests = copyStringSliceNonNil(d.ObservedPackageDigests)
	return d
}

func redactFrozenPathManifest(fp *port.FrozenPathManifest) *port.FrozenPathManifest {
	if fp == nil {
		return nil
	}
	out := *fp
	out.SymlinkPath = redactPathStr(fp.SymlinkPath)
	out.SymlinkTarget = redactPathStr(fp.SymlinkTarget)
	if len(fp.RCFiles) == 0 {
		out.RCFiles = []port.FrozenRCEntry{}
	} else {
		out.RCFiles = make([]port.FrozenRCEntry, len(fp.RCFiles))
		for i, rc := range fp.RCFiles {
			rc.Path = redactPathStr(rc.Path)
			rc.DirEntry = redactPathStr(rc.DirEntry)
			out.RCFiles[i] = rc
		}
	}
	if fp.WindowsUserPath != nil {
		w := *fp.WindowsUserPath
		w.Entry = redactPathStr(w.Entry)
		out.WindowsUserPath = &w
	}
	return &out
}

func redactUninstallJournal(j port.UninstallJournal) port.UninstallJournal {
	out := j
	out.Request.Hosts = copyStringSliceNonNil(j.Request.Hosts)
	t := j.Request.ResolvedTargets
	var frozenFileID *port.FrozenFileIdentity
	if t.FrozenBinaryFileIdentity != nil {
		cp := *t.FrozenBinaryFileIdentity
		frozenFileID = &cp
	}
	out.Request.ResolvedTargets = port.UninstallJournalTargets{
		ConfigDir:                   redactPathStr(t.ConfigDir),
		CacheDir:                    redactPathStr(t.CacheDir),
		DataDir:                     redactPathStr(t.DataDir),
		StableBinaryPath:            redactPathStr(t.StableBinaryPath),
		SocketPath:                  redactPathStr(t.SocketPath),
		PiPackageDir:                redactPathStr(t.PiPackageDir),
		HostSettings:                redactStringMapPath(t.HostSettings),
		ResolvedHostSettingsTargets: redactStringMapPath(t.ResolvedHostSettingsTargets),
		HostHooks:                   redactStringMapPath(t.HostHooks),
		ResolvedHostHooksTargets:    redactStringMapPath(t.ResolvedHostHooksTargets),
		HostSkills:                  redactStringMapPath(t.HostSkills),
		BinaryFrozen:                t.BinaryFrozen,
		FrozenBinarySHA256:          t.FrozenBinarySHA256,
		FrozenBinaryPublishGenID:    t.FrozenBinaryPublishGenID,
		FrozenBinaryFileIdentity:    frozenFileID,
		FrozenPath:                  redactFrozenPathManifest(t.FrozenPath),
		UpdateStageDir:              redactPathStr(t.UpdateStageDir),
	}
	if len(j.Steps) == 0 {
		out.Steps = []port.UninstallJournalStep{}
	} else {
		out.Steps = make([]port.UninstallJournalStep, len(j.Steps))
		for i, s := range j.Steps {
			s.Message = layout.RedactText(s.Message)
			s.AffectedPaths = redactStringSlicePath(s.AffectedPaths)
			s.PreservedPaths = redactStringSlicePath(s.PreservedPaths)
			s.ExpectedRestoredSources = copyStringSliceNonNil(s.ExpectedRestoredSources)
			out.Steps[i] = s
		}
	}
	return out
}

// RedactUninstallPlan returns a display-redacted projection of an UninstallPlan with non-nil public slices.
func RedactUninstallPlan(p port.UninstallPlan) port.UninstallPlan {
	out := p
	if p.JournalSummary != nil {
		j := redactUninstallJournal(*p.JournalSummary)
		out.JournalSummary = &j
	}
	out.BlockingReasons = redactStringSliceText(p.BlockingReasons)
	if len(p.Dependencies) == 0 {
		out.Dependencies = []port.HostDependencySnapshot{}
	} else {
		out.Dependencies = make([]port.HostDependencySnapshot, len(p.Dependencies))
		for i, d := range p.Dependencies {
			out.Dependencies[i] = redactHostDependencySnapshot(d)
		}
	}
	if len(p.Steps) == 0 {
		out.Steps = []port.UninstallStepPlan{}
	} else {
		out.Steps = make([]port.UninstallStepPlan, len(p.Steps))
		for i, s := range p.Steps {
			s.AffectedPaths = redactStringSlicePath(s.AffectedPaths)
			s.ForeignWarning = layout.RedactText(s.ForeignWarning)
			s.ManualNote = layout.RedactText(s.ManualNote)
			out.Steps[i] = s
		}
	}
	out.ManualFollowups = redactStringSliceText(p.ManualFollowups)
	return out
}

// RedactUninstallReport returns a display-redacted projection of an UninstallReport with non-nil public slices.
func RedactUninstallReport(r port.UninstallReport) port.UninstallReport {
	out := r
	out.Error = layout.RedactText(r.Error)
	out.JournalPath = redactPathStr(r.JournalPath)
	if len(r.Steps) == 0 {
		out.Steps = []port.UninstallStepResult{}
	} else {
		out.Steps = make([]port.UninstallStepResult, len(r.Steps))
		for i, s := range r.Steps {
			s.Message = layout.RedactText(s.Message)
			s.AffectedPaths = redactStringSlicePath(s.AffectedPaths)
			s.PreservedPaths = redactStringSlicePath(s.PreservedPaths)
			out.Steps[i] = s
		}
	}
	out.ManualFollowups = redactStringSliceText(r.ManualFollowups)
	return out
}

// RedactUpdateCheck returns a display-redacted projection of an UpdateCheck summary.
func RedactUpdateCheck(c port.UpdateCheck) port.UpdateCheck {
	c.Mode = layout.RedactText(c.Mode)
	c.CurrentVersion = layout.RedactText(c.CurrentVersion)
	c.LatestVersion = layout.RedactText(c.LatestVersion)
	c.LastAction = layout.RedactText(c.LastAction)
	c.LastReason = layout.RedactText(c.LastReason)
	c.LastError = layout.RedactText(c.LastError)
	return c
}

// RedactUpdateReport returns a display-redacted projection of an UpdateReport with non-nil PostApplyActions.
func RedactUpdateReport(r port.UpdateReport) port.UpdateReport {
	out := r
	out.Mode = layout.RedactText(r.Mode)
	out.Reason = layout.RedactText(r.Reason)
	out.ErrorCode = layout.RedactText(r.ErrorCode)
	out.Error = layout.RedactText(r.Error)
	out.CurrentVersion = layout.RedactText(r.CurrentVersion)
	out.PreviousVersion = layout.RedactText(r.PreviousVersion)
	out.LatestVersion = layout.RedactText(r.LatestVersion)
	out.BinaryPath = redactPathStr(r.BinaryPath)
	out.DownloadSource = layout.RedactText(r.DownloadSource)
	if len(r.PostApplyActions) == 0 {
		out.PostApplyActions = []port.PostApplyAction{}
	} else {
		out.PostApplyActions = make([]port.PostApplyAction, len(r.PostApplyActions))
		for i, a := range r.PostApplyActions {
			a.Target = redactPathStr(a.Target)
			a.Message = layout.RedactText(a.Message)
			out.PostApplyActions[i] = a
		}
	}
	if len(r.PostCommitWarnings) > 0 {
		out.PostCommitWarnings = redactStringSliceText(r.PostCommitWarnings)
	}
	return out
}
