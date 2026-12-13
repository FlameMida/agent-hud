package config

import "sort"

// SecurityWarning reports a blocked unsafe configuration entry (e.g., workspace customSegments).
type SecurityWarning struct {
	SourcePath string `json:"sourcePath,omitempty"`
	BlockedKey string `json:"blockedKey"`
	Reason     string `json:"reason"`
}

const blockedCustomCmdReason = "workspace .agent-hud.jsonc cannot define or override customSegments executable commands"

// MergeWorkspaceOverlay merges safe workspace settings onto global Profile while stripping
// any workspace-defined customSegments commands and emitting deterministic SecurityWarnings.
func MergeWorkspaceOverlay(global, workspace Profile, hasWorkspaceCustomCmds bool) (Profile, []SecurityWarning) {
	merged := cloneProfile(global)
	var warnings []SecurityWarning

	// 1. Inspect and strictly reject workspace customSegments.
	if len(workspace.CustomSegments) > 0 {
		keys := make([]string, 0, len(workspace.CustomSegments))
		for k := range workspace.CustomSegments {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			warnings = append(warnings, SecurityWarning{
				BlockedKey: "customSegments." + k,
				Reason:     blockedCustomCmdReason,
			})
		}
	} else if hasWorkspaceCustomCmds {
		warnings = append(warnings, SecurityWarning{
			BlockedKey: "customSegments",
			Reason:     blockedCustomCmdReason,
		})
	}

	// 2. Overlay safe workspace fields.
	if workspace.Preset != "" {
		merged.Preset = workspace.Preset
		if base, err := PresetProfile(workspace.Preset); err == nil && len(workspace.Layout.Rows) == 0 {
			merged.Layout.Rows = cloneRows(base.Layout.Rows)
			if workspace.Layout.Narrow.HideSegments == nil && len(workspace.Layout.Narrow.Rows) == 0 {
				merged.Layout.Narrow.HideSegments = cloneStringSlice(base.Layout.Narrow.HideSegments)
			}
		}
	}
	if workspace.Locale != "" {
		merged.Locale = workspace.Locale
	}
	if workspace.HUDLocale != "" {
		merged.HUDLocale = workspace.HUDLocale
	}
	if len(workspace.Layout.Rows) > 0 {
		merged.Layout.Rows = cloneRows(workspace.Layout.Rows)
	}
	if workspace.Layout.HorizontalPadding > 0 {
		merged.Layout.HorizontalPadding = workspace.Layout.HorizontalPadding
	}
	if workspace.Layout.Narrow.Breakpoint > 0 {
		merged.Layout.Narrow.Breakpoint = workspace.Layout.Narrow.Breakpoint
	}
	if len(workspace.Layout.Narrow.Rows) > 0 {
		merged.Layout.Narrow.Rows = cloneRows(workspace.Layout.Narrow.Rows)
	}
	if workspace.Layout.Narrow.HideSegments != nil {
		merged.Layout.Narrow.HideSegments = cloneStringSlice(workspace.Layout.Narrow.HideSegments)
	}

	// Metrics
	merged.Metrics.Default = mergeMetricSpec(merged.Metrics.Default, workspace.Metrics.Default)
	if len(workspace.Metrics.Modules) > 0 {
		if merged.Metrics.Modules == nil {
			merged.Metrics.Modules = make(map[string]MetricDisplaySpec, len(workspace.Metrics.Modules))
		}
		for mod, spec := range workspace.Metrics.Modules {
			merged.Metrics.Modules[mod] = mergeMetricSpec(merged.Metrics.Modules[mod], spec)
		}
	}

	// Theme
	if workspace.Theme.Icons != "" {
		merged.Theme.Icons = workspace.Theme.Icons
	}
	if workspace.Theme.Separator != "" {
		merged.Theme.Separator = workspace.Theme.Separator
	}
	mergeColors(&merged.Theme.Colors, workspace.Theme.Colors)

	// Thresholds
	mergeThresholds(&merged.Thresholds, workspace.Thresholds)

	// Cost
	if workspace.Cost.Currency != "" {
		merged.Cost.Currency = workspace.Cost.Currency
	}
	if workspace.Cost.FXRateCNY > 0 {
		merged.Cost.FXRateCNY = workspace.Cost.FXRateCNY
	}
	if workspace.Cost.ShowDaily != nil {
		v := *workspace.Cost.ShowDaily
		merged.Cost.ShowDaily = &v
	}
	if workspace.Cost.ShowWeekly != nil {
		v := *workspace.Cost.ShowWeekly
		merged.Cost.ShowWeekly = &v
	}

	// Behavior
	if workspace.Behavior.ActivityRetentionSec != nil {
		v := *workspace.Behavior.ActivityRetentionSec
		merged.Behavior.ActivityRetentionSec = &v
	}

	// Host overrides (recursively stripping any nested customSegments).
	if len(workspace.HostOverrides) > 0 {
		if merged.HostOverrides == nil {
			merged.HostOverrides = make(map[string]*Profile, len(workspace.HostOverrides))
		}
		hosts := make([]string, 0, len(workspace.HostOverrides))
		for h := range workspace.HostOverrides {
			hosts = append(hosts, h)
		}
		sort.Strings(hosts)
		for _, h := range hosts {
			ov := workspace.HostOverrides[h]
			if ov == nil {
				continue
			}
			sanitized, nestedWarns := stripCustomSegmentsRecursive(*ov, "hostOverrides."+h)
			warnings = append(warnings, nestedWarns...)
			if existing, ok := merged.HostOverrides[h]; ok && existing != nil {
				combined, combWarns := MergeWorkspaceOverlay(*existing, sanitized, false)
				warnings = append(warnings, combWarns...)
				merged.HostOverrides[h] = &combined
			} else {
				merged.HostOverrides[h] = &sanitized
			}
		}
	}

	return merged, warnings
}

func stripCustomSegmentsRecursive(p Profile, prefix string) (Profile, []SecurityWarning) {
	cp := cloneProfile(p)
	var warnings []SecurityWarning
	if len(cp.CustomSegments) > 0 {
		ckeys := make([]string, 0, len(cp.CustomSegments))
		for ck := range cp.CustomSegments {
			ckeys = append(ckeys, ck)
		}
		sort.Strings(ckeys)
		for _, ck := range ckeys {
			warnings = append(warnings, SecurityWarning{
				BlockedKey: prefix + ".customSegments." + ck,
				Reason:     blockedCustomCmdReason,
			})
		}
		cp.CustomSegments = nil
	}
	if len(cp.HostOverrides) > 0 {
		hosts := make([]string, 0, len(cp.HostOverrides))
		for h := range cp.HostOverrides {
			hosts = append(hosts, h)
		}
		sort.Strings(hosts)
		for _, h := range hosts {
			inner := cp.HostOverrides[h]
			if inner == nil {
				continue
			}
			cleaned, innerWarns := stripCustomSegmentsRecursive(*inner, prefix+".hostOverrides."+h)
			warnings = append(warnings, innerWarns...)
			cp.HostOverrides[h] = &cleaned
		}
	}
	return cp, warnings
}

func cloneProfile(p Profile) Profile {
	out := p
	out.Layout.Rows = cloneRows(p.Layout.Rows)
	out.Layout.Narrow.Rows = cloneRows(p.Layout.Narrow.Rows)
	if p.Layout.Narrow.HideSegments != nil {
		out.Layout.Narrow.HideSegments = cloneStringSlice(p.Layout.Narrow.HideSegments)
	}
	if p.Metrics.Modules != nil {
		out.Metrics.Modules = make(map[string]MetricDisplaySpec, len(p.Metrics.Modules))
		for k, v := range p.Metrics.Modules {
			out.Metrics.Modules[k] = v
		}
	}
	if p.Cost.ShowDaily != nil {
		v := *p.Cost.ShowDaily
		out.Cost.ShowDaily = &v
	}
	if p.Cost.ShowWeekly != nil {
		v := *p.Cost.ShowWeekly
		out.Cost.ShowWeekly = &v
	}
	if p.Behavior.ActivityRetentionSec != nil {
		v := *p.Behavior.ActivityRetentionSec
		out.Behavior.ActivityRetentionSec = &v
	}
	if p.CustomSegments != nil {
		out.CustomSegments = make(map[string]CustomSegmentSpec, len(p.CustomSegments))
		for k, v := range p.CustomSegments {
			out.CustomSegments[k] = v
		}
	}
	if p.HostOverrides != nil {
		out.HostOverrides = make(map[string]*Profile, len(p.HostOverrides))
		for k, v := range p.HostOverrides {
			if v != nil {
				cp := cloneProfile(*v)
				out.HostOverrides[k] = &cp
			}
		}
	}
	return out
}

func mergeColors(dst *ColorPalette, src ColorPalette) {
	if src.OK != "" {
		dst.OK = src.OK
	}
	if src.Warn != "" {
		dst.Warn = src.Warn
	}
	if src.Critical != "" {
		dst.Critical = src.Critical
	}
	if src.Model != "" {
		dst.Model = src.Model
	}
	if src.Project != "" {
		dst.Project = src.Project
	}
	if src.Git != "" {
		dst.Git = src.Git
	}
	if src.Muted != "" {
		dst.Muted = src.Muted
	}
	if src.Accent != "" {
		dst.Accent = src.Accent
	}
	if src.Separator != "" {
		dst.Separator = src.Separator
	}
	if src.Number != "" {
		dst.Number = src.Number
	}
}

func mergeThresholds(dst *ThresholdsSpec, src ThresholdsSpec) {
	if src.Context.Warn > 0 {
		dst.Context.Warn = src.Context.Warn
	}
	if src.Context.Critical > 0 {
		dst.Context.Critical = src.Context.Critical
	}
	if src.Quota.Warn > 0 {
		dst.Quota.Warn = src.Quota.Warn
	}
	if src.Quota.Critical > 0 {
		dst.Quota.Critical = src.Quota.Critical
	}
	if src.Memory.Warn > 0 {
		dst.Memory.Warn = src.Memory.Warn
	}
	if src.Memory.Critical > 0 {
		dst.Memory.Critical = src.Memory.Critical
	}
}
