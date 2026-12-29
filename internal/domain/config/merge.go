package config

import "sort"

// SecurityWarning reports a blocked unsafe configuration entry (e.g., workspace customSegments
// or workspace attempts to relax global offline/auto-refresh restrictions).
type SecurityWarning struct {
	SourcePath string `json:"sourcePath,omitempty"`
	BlockedKey string `json:"blockedKey"`
	Reason     string `json:"reason"`
}

const (
	blockedCustomCmdReason           = "workspace .agent-hud.jsonc cannot define or override customSegments executable commands"
	blockedRelaxOfflineReason        = "workspace .agent-hud.jsonc cannot relax global offline mode"
	blockedRelaxPricingReason        = "workspace .agent-hud.jsonc cannot re-enable globally disabled pricing.autoRefresh"
	blockedRelaxAgyAutoSyncReason    = "workspace .agent-hud.jsonc cannot re-enable globally disabled quota.agyAutoSync"
	blockedRelaxUpdateModeReason     = "workspace .agent-hud.jsonc cannot relax global update.mode"
	blockedRelaxUpdateIntervalReason = "workspace .agent-hud.jsonc cannot shorten global update.checkIntervalHours"
	blockedRelaxAgyLocalDbReason     = "workspace .agent-hud.jsonc cannot re-enable globally disabled behavior.agyLocalDb"
)

func updateModeRank(mode string) int {
	switch mode {
	case "off":
		return 2
	case "notify":
		return 1
	default:
		return 0
	}
}

type globalNetRestrictions struct {
	offline                bool
	pricingDisabled        bool
	agyDisabled            bool
	agyLocalDbDisabled     bool
	updateModeRank         int
	updateIntervalBaseline int
}

func computeNetRestrictions(root, host Profile) globalNetRestrictions {
	offline := boolPtrTrue(root.Behavior.Offline) || boolPtrTrue(host.Behavior.Offline)
	modeRank := updateModeRank(root.UpdateModeValue())
	if offline {
		modeRank = 2
	}
	return globalNetRestrictions{
		offline:                offline,
		pricingDisabled:        offline || boolPtrFalse(root.Pricing.AutoRefresh) || boolPtrFalse(host.Pricing.AutoRefresh),
		agyDisabled:            offline || boolPtrFalse(root.Quota.AgyAutoSync) || boolPtrFalse(host.Quota.AgyAutoSync),
		agyLocalDbDisabled:     boolPtrFalse(root.Behavior.AgyLocalDb) || boolPtrFalse(host.Behavior.AgyLocalDb),
		updateModeRank:         modeRank,
		updateIntervalBaseline: root.UpdateCheckIntervalHoursValue(),
	}
}

// ApplyGlobalProfile overlays a trusted global configuration onto a preset base profile,
// preserving all global fields including customSegments, pricing, quota, behavior, and hostOverrides.
func ApplyGlobalProfile(base, global Profile) Profile {
	out := cloneProfile(base)
	overlayProfileFields(&out, global)
	if len(global.CustomSegments) > 0 {
		if out.CustomSegments == nil {
			out.CustomSegments = make(map[string]CustomSegmentSpec, len(global.CustomSegments))
		}
		for k, v := range global.CustomSegments {
			out.CustomSegments[k] = v
		}
	}
	if len(global.HostOverrides) > 0 {
		if out.HostOverrides == nil {
			out.HostOverrides = make(map[string]*Profile, len(global.HostOverrides))
		}
		hosts := make([]string, 0, len(global.HostOverrides))
		for h := range global.HostOverrides {
			hosts = append(hosts, h)
		}
		sort.Strings(hosts)
		for _, h := range hosts {
			ov := global.HostOverrides[h]
			if ov == nil {
				continue
			}
			if existing, ok := out.HostOverrides[h]; ok && existing != nil {
				combined := ApplyGlobalProfile(*existing, *ov)
				out.HostOverrides[h] = &combined
			} else {
				cp := cloneProfile(*ov)
				out.HostOverrides[h] = &cp
			}
		}
	}
	return out
}

// MergeWorkspaceOverlay merges safe workspace settings onto global Profile while stripping
// any workspace-defined customSegments commands and blocking any workspace attempt (root or
// hostOverrides.<host>) to relax global offline or auto-refresh restrictions.
func MergeWorkspaceOverlay(global, workspace Profile, hasWorkspaceCustomCmds bool) (Profile, []SecurityWarning) {
	return mergeWorkspaceWithRestrictions(global, workspace, hasWorkspaceCustomCmds, computeNetRestrictions(global, Profile{}), "")
}

func mergeWorkspaceWithRestrictions(global, workspace Profile, hasWorkspaceCustomCmds bool, restrict globalNetRestrictions, keyPrefix string) (Profile, []SecurityWarning) {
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
				BlockedKey: keyPrefix + "customSegments." + k,
				Reason:     blockedCustomCmdReason,
			})
		}
	} else if hasWorkspaceCustomCmds {
		warnings = append(warnings, SecurityWarning{
			BlockedKey: keyPrefix + "customSegments",
			Reason:     blockedCustomCmdReason,
		})
	}

	// 2. Sanitize workspace network toggles against global restrictions (strict monotonic tightening).
	wsCopy := cloneProfile(workspace)
	wsCopy.CustomSegments = nil
	wsCopy.HostOverrides = nil

	if restrict.offline && boolPtrFalse(wsCopy.Behavior.Offline) {
		wsCopy.Behavior.Offline = nil
		warnings = append(warnings, SecurityWarning{
			BlockedKey: keyPrefix + "behavior.offline",
			Reason:     blockedRelaxOfflineReason,
		})
	}
	if restrict.agyLocalDbDisabled && boolPtrTrue(wsCopy.Behavior.AgyLocalDb) {
		wsCopy.Behavior.AgyLocalDb = nil
		warnings = append(warnings, SecurityWarning{
			BlockedKey: keyPrefix + "behavior.agyLocalDb",
			Reason:     blockedRelaxAgyLocalDbReason,
		})
	}
	if restrict.pricingDisabled && boolPtrTrue(wsCopy.Pricing.AutoRefresh) {
		wsCopy.Pricing.AutoRefresh = nil
		warnings = append(warnings, SecurityWarning{
			BlockedKey: keyPrefix + "pricing.autoRefresh",
			Reason:     blockedRelaxPricingReason,
		})
	}
	if restrict.agyDisabled && boolPtrTrue(wsCopy.Quota.AgyAutoSync) {
		wsCopy.Quota.AgyAutoSync = nil
		warnings = append(warnings, SecurityWarning{
			BlockedKey: keyPrefix + "quota.agyAutoSync",
			Reason:     blockedRelaxAgyAutoSyncReason,
		})
	}
	if wsCopy.Update.Mode != "" && updateModeRank(wsCopy.Update.Mode) < restrict.updateModeRank {
		wsCopy.Update.Mode = ""
		warnings = append(warnings, SecurityWarning{
			BlockedKey: keyPrefix + "update.mode",
			Reason:     blockedRelaxUpdateModeReason,
		})
	}
	if wsCopy.Update.CheckIntervalHours != nil && *wsCopy.Update.CheckIntervalHours < restrict.updateIntervalBaseline {
		wsCopy.Update.CheckIntervalHours = nil
		warnings = append(warnings, SecurityWarning{
			BlockedKey: keyPrefix + "update.checkIntervalHours",
			Reason:     blockedRelaxUpdateIntervalReason,
		})
	}

	// 3. Overlay safe fields.
	overlayProfileFields(&merged, wsCopy)

	// 4. Host overrides (recursively stripping nested customSegments and blocking network relaxations).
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
			var existingGlobalHost Profile
			if existing, ok := merged.HostOverrides[h]; ok && existing != nil {
				existingGlobalHost = *existing
			}
			hostRestrict := globalNetRestrictions{
				offline:                restrict.offline || boolPtrTrue(existingGlobalHost.Behavior.Offline),
				pricingDisabled:        restrict.pricingDisabled || boolPtrTrue(existingGlobalHost.Behavior.Offline) || boolPtrFalse(existingGlobalHost.Pricing.AutoRefresh),
				agyDisabled:            restrict.agyDisabled || boolPtrTrue(existingGlobalHost.Behavior.Offline) || boolPtrFalse(existingGlobalHost.Quota.AgyAutoSync),
				agyLocalDbDisabled:     restrict.agyLocalDbDisabled || boolPtrFalse(existingGlobalHost.Behavior.AgyLocalDb),
				updateModeRank:         restrict.updateModeRank,
				updateIntervalBaseline: restrict.updateIntervalBaseline,
			}
			combined, hostWarns := mergeWorkspaceWithRestrictions(
				existingGlobalHost,
				*ov,
				false,
				hostRestrict,
				keyPrefix+"hostOverrides."+h+".",
			)
			warnings = append(warnings, hostWarns...)
			merged.HostOverrides[h] = &combined
		}
	}

	// 5. Monotonic root tightening: when root behavior.agyLocalDb is explicitly false in the
	// merged profile (e.g., workspace root sets false over global hostOverrides.agy: true),
	// clamp all merged HostOverrides[*].Behavior.AgyLocalDb to false so display flattening
	// agrees with ResolveEffectiveAgyLocalDb.
	if keyPrefix == "" && boolPtrFalse(merged.Behavior.AgyLocalDb) && len(merged.HostOverrides) > 0 {
		for _, ov := range merged.HostOverrides {
			if ov != nil {
				f := false
				ov.Behavior.AgyLocalDb = &f
			}
		}
	}

	return merged, warnings
}

func overlayProfileFields(dst *Profile, src Profile) {
	if src.ProvenanceResolved {
		if src.Preset != "" {
			dst.Preset = src.Preset
			if base, err := PresetProfile(src.Preset); err == nil {
				if !src.ExplicitWideRows {
					dst.Layout.Rows = cloneRows(base.Layout.Rows)
					dst.ExplicitWideRows = false
				}
				if !src.ExplicitNarrowRows {
					dst.Layout.Narrow.Rows = cloneRows(base.Layout.Narrow.Rows)
					dst.ExplicitNarrowRows = false
				}
				if !src.ExplicitHideSegments {
					dst.Layout.Narrow.HideSegments = cloneStringSlice(base.Layout.Narrow.HideSegments)
					dst.ExplicitHideSegments = false
				}
			}
		}
		dst.ProvenanceResolved = true
	} else if src.Preset != "" {
		dst.Preset = src.Preset
		if base, err := PresetProfile(src.Preset); err == nil {
			if len(src.Layout.Rows) == 0 {
				dst.Layout.Rows = cloneRows(base.Layout.Rows)
				dst.ExplicitWideRows = false
			}
			if len(src.Layout.Narrow.Rows) == 0 {
				dst.Layout.Narrow.Rows = cloneRows(base.Layout.Narrow.Rows)
				dst.ExplicitNarrowRows = false
			}
			if src.Layout.Narrow.HideSegments == nil {
				dst.Layout.Narrow.HideSegments = cloneStringSlice(base.Layout.Narrow.HideSegments)
				dst.ExplicitHideSegments = false
			}
			dst.ProvenanceResolved = true
		}
	}
	if src.Locale != "" {
		dst.Locale = src.Locale
	}
	if src.HUDLocale != "" {
		dst.HUDLocale = src.HUDLocale
	}
	if src.ProvenanceResolved {
		if src.ExplicitWideRows {
			dst.Layout.Rows = cloneRows(src.Layout.Rows)
			dst.ExplicitWideRows = true
		} else if src.Preset == "" && len(src.Layout.Rows) > 0 {
			dst.Layout.Rows = cloneRows(src.Layout.Rows)
			dst.ExplicitWideRows = false
		}
	} else if len(src.Layout.Rows) > 0 {
		dst.Layout.Rows = cloneRows(src.Layout.Rows)
		dst.ExplicitWideRows = true
	}
	if src.Layout.HorizontalPadding > 0 {
		dst.Layout.HorizontalPadding = src.Layout.HorizontalPadding
	}
	if src.Layout.PaddingLeft != nil {
		v := *src.Layout.PaddingLeft
		dst.Layout.PaddingLeft = &v
	}
	if src.Layout.PaddingRight != nil {
		v := *src.Layout.PaddingRight
		dst.Layout.PaddingRight = &v
	}
	if src.Layout.PaddingTop != nil {
		v := *src.Layout.PaddingTop
		dst.Layout.PaddingTop = &v
	}
	if src.Layout.RowGap != nil {
		v := *src.Layout.RowGap
		dst.Layout.RowGap = &v
	}
	if src.Layout.AlignMode != "" {
		dst.Layout.AlignMode = src.Layout.AlignMode
	}
	if src.Layout.MinGap != nil {
		v := *src.Layout.MinGap
		dst.Layout.MinGap = &v
	}
	if src.Layout.Path.Style != "" {
		dst.Layout.Path.Style = src.Layout.Path.Style
	}
	if src.Layout.Path.Depth != nil {
		v := *src.Layout.Path.Depth
		dst.Layout.Path.Depth = &v
	}
	if src.Layout.Path.MaxLength != nil {
		v := *src.Layout.Path.MaxLength
		dst.Layout.Path.MaxLength = &v
	}
	if src.Layout.Narrow.Breakpoint > 0 {
		dst.Layout.Narrow.Breakpoint = src.Layout.Narrow.Breakpoint
	}
	if src.ProvenanceResolved {
		if src.ExplicitNarrowRows {
			dst.Layout.Narrow.Rows = cloneRows(src.Layout.Narrow.Rows)
			dst.ExplicitNarrowRows = true
		} else if src.Preset == "" && len(src.Layout.Narrow.Rows) > 0 {
			dst.Layout.Narrow.Rows = cloneRows(src.Layout.Narrow.Rows)
			dst.ExplicitNarrowRows = false
		}
		if src.ExplicitHideSegments {
			dst.Layout.Narrow.HideSegments = cloneStringSlice(src.Layout.Narrow.HideSegments)
			dst.ExplicitHideSegments = true
		} else if src.Preset == "" && src.Layout.Narrow.HideSegments != nil {
			dst.Layout.Narrow.HideSegments = cloneStringSlice(src.Layout.Narrow.HideSegments)
			dst.ExplicitHideSegments = false
		}
	} else {
		if len(src.Layout.Narrow.Rows) > 0 {
			dst.Layout.Narrow.Rows = cloneRows(src.Layout.Narrow.Rows)
			dst.ExplicitNarrowRows = true
		}
		if src.Layout.Narrow.HideSegments != nil {
			dst.Layout.Narrow.HideSegments = cloneStringSlice(src.Layout.Narrow.HideSegments)
			dst.ExplicitHideSegments = true
		}
	}

	// Metrics
	dst.Metrics.Default = mergeMetricSpec(dst.Metrics.Default, src.Metrics.Default)
	if len(src.Metrics.Modules) > 0 {
		if dst.Metrics.Modules == nil {
			dst.Metrics.Modules = make(map[string]MetricDisplaySpec, len(src.Metrics.Modules))
		}
		for mod, spec := range src.Metrics.Modules {
			dst.Metrics.Modules[mod] = mergeMetricSpec(dst.Metrics.Modules[mod], spec)
		}
	}

	// Theme
	if src.Theme.Name != "" {
		dst.Theme.Name = src.Theme.Name
	}
	if src.Theme.Icons != "" {
		dst.Theme.Icons = src.Theme.Icons
	}
	if src.Theme.Separator != "" {
		dst.Theme.Separator = src.Theme.Separator
	}
	mergeColors(&dst.Theme.Colors, src.Theme.Colors)

	// Thresholds
	mergeThresholds(&dst.Thresholds, src.Thresholds)

	// Context
	if src.Context.BudgetMode != "" {
		dst.Context.BudgetMode = src.Context.BudgetMode
	}

	// Cost
	if src.Cost.Enabled != nil {
		v := *src.Cost.Enabled
		dst.Cost.Enabled = &v
	}
	if src.Cost.Currency != "" {
		dst.Cost.Currency = src.Cost.Currency
	}
	if src.Cost.FXRateCNY > 0 {
		dst.Cost.FXRateCNY = src.Cost.FXRateCNY
	}
	if src.Cost.ShowDaily != nil {
		v := *src.Cost.ShowDaily
		dst.Cost.ShowDaily = &v
	}
	if src.Cost.ShowWeekly != nil {
		v := *src.Cost.ShowWeekly
		dst.Cost.ShowWeekly = &v
	}
	if src.Cost.Source != "" {
		dst.Cost.Source = src.Cost.Source
	}

	// Behavior
	if src.Behavior.ActivityRetentionSec != nil {
		v := *src.Behavior.ActivityRetentionSec
		dst.Behavior.ActivityRetentionSec = &v
	}
	if src.Behavior.Offline != nil {
		v := *src.Behavior.Offline
		dst.Behavior.Offline = &v
	}
	if src.Behavior.AgyLocalDb != nil {
		v := *src.Behavior.AgyLocalDb
		dst.Behavior.AgyLocalDb = &v
	}

	// Pricing, Quota & Update
	mergePricingSpec(&dst.Pricing, src.Pricing)
	mergeQuotaSpec(&dst.Quota, src.Quota)
	mergeUpdateSpec(&dst.Update, src.Update)
}

func mergeUpdateSpec(dst *UpdateSpec, src UpdateSpec) {
	if src.Mode != "" {
		dst.Mode = src.Mode
	}
	if src.CheckIntervalHours != nil {
		v := *src.CheckIntervalHours
		dst.CheckIntervalHours = &v
	}
}

func clonePricingOverrideSpec(src PricingOverrideSpec) PricingOverrideSpec {
	var out PricingOverrideSpec
	if src.Input != nil {
		v := *src.Input
		out.Input = &v
	}
	if src.Output != nil {
		v := *src.Output
		out.Output = &v
	}
	if src.CacheRead != nil {
		v := *src.CacheRead
		out.CacheRead = &v
	}
	if src.CacheWrite5m != nil {
		v := *src.CacheWrite5m
		out.CacheWrite5m = &v
	}
	if src.CacheWrite1h != nil {
		v := *src.CacheWrite1h
		out.CacheWrite1h = &v
	}
	if src.ContextWindow != nil {
		v := *src.ContextWindow
		out.ContextWindow = &v
	}
	return out
}

func mergePricingOverrideSpec(dst, src PricingOverrideSpec) PricingOverrideSpec {
	out := clonePricingOverrideSpec(dst)
	if src.Input != nil {
		v := *src.Input
		out.Input = &v
	}
	if src.Output != nil {
		v := *src.Output
		out.Output = &v
	}
	if src.CacheRead != nil {
		v := *src.CacheRead
		out.CacheRead = &v
	}
	if src.CacheWrite5m != nil {
		v := *src.CacheWrite5m
		out.CacheWrite5m = &v
	}
	if src.CacheWrite1h != nil {
		v := *src.CacheWrite1h
		out.CacheWrite1h = &v
	}
	if src.ContextWindow != nil {
		v := *src.ContextWindow
		out.ContextWindow = &v
	}
	return out
}

func mergePricingSpec(dst *PricingSpec, src PricingSpec) {
	if src.AutoRefresh != nil {
		v := *src.AutoRefresh
		dst.AutoRefresh = &v
	}
	if src.RefreshHours != nil {
		v := *src.RefreshHours
		dst.RefreshHours = &v
	}
	if len(src.Overrides) > 0 {
		if dst.Overrides == nil {
			dst.Overrides = make(map[string]PricingOverrideSpec, len(src.Overrides))
		}
		for k, v := range src.Overrides {
			dst.Overrides[k] = mergePricingOverrideSpec(dst.Overrides[k], v)
		}
	}
	if len(src.ChannelMultipliers) > 0 {
		if dst.ChannelMultipliers == nil {
			dst.ChannelMultipliers = make(map[string]float64, len(src.ChannelMultipliers))
		}
		for k, v := range src.ChannelMultipliers {
			dst.ChannelMultipliers[k] = v
		}
	}
}

func mergeQuotaSpec(dst *QuotaSpec, src QuotaSpec) {
	if src.AgyAutoSync != nil {
		v := *src.AgyAutoSync
		dst.AgyAutoSync = &v
	}
	if src.AgySyncCooldownSec != nil {
		v := *src.AgySyncCooldownSec
		dst.AgySyncCooldownSec = &v
	}
}

func cloneProfile(p Profile) Profile {
	out := p
	out.Layout.Rows = cloneRows(p.Layout.Rows)
	out.Layout.Narrow.Rows = cloneRows(p.Layout.Narrow.Rows)
	if p.Layout.Narrow.HideSegments != nil {
		out.Layout.Narrow.HideSegments = cloneStringSlice(p.Layout.Narrow.HideSegments)
	}
	if p.Layout.PaddingLeft != nil {
		v := *p.Layout.PaddingLeft
		out.Layout.PaddingLeft = &v
	}
	if p.Layout.PaddingRight != nil {
		v := *p.Layout.PaddingRight
		out.Layout.PaddingRight = &v
	}
	if p.Layout.PaddingTop != nil {
		v := *p.Layout.PaddingTop
		out.Layout.PaddingTop = &v
	}
	if p.Layout.RowGap != nil {
		v := *p.Layout.RowGap
		out.Layout.RowGap = &v
	}
	if p.Layout.MinGap != nil {
		v := *p.Layout.MinGap
		out.Layout.MinGap = &v
	}
	if p.Layout.Path.Depth != nil {
		v := *p.Layout.Path.Depth
		out.Layout.Path.Depth = &v
	}
	if p.Layout.Path.MaxLength != nil {
		v := *p.Layout.Path.MaxLength
		out.Layout.Path.MaxLength = &v
	}
	if p.Metrics.Modules != nil {
		out.Metrics.Modules = make(map[string]MetricDisplaySpec, len(p.Metrics.Modules))
		for k, v := range p.Metrics.Modules {
			out.Metrics.Modules[k] = v
		}
	}
	if p.Cost.Enabled != nil {
		v := *p.Cost.Enabled
		out.Cost.Enabled = &v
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
	if p.Behavior.Offline != nil {
		v := *p.Behavior.Offline
		out.Behavior.Offline = &v
	}
	if p.Behavior.AgyLocalDb != nil {
		v := *p.Behavior.AgyLocalDb
		out.Behavior.AgyLocalDb = &v
	}
	if p.Pricing.AutoRefresh != nil {
		v := *p.Pricing.AutoRefresh
		out.Pricing.AutoRefresh = &v
	}
	if p.Pricing.RefreshHours != nil {
		v := *p.Pricing.RefreshHours
		out.Pricing.RefreshHours = &v
	}
	if p.Pricing.Overrides != nil {
		out.Pricing.Overrides = make(map[string]PricingOverrideSpec, len(p.Pricing.Overrides))
		for k, v := range p.Pricing.Overrides {
			out.Pricing.Overrides[k] = clonePricingOverrideSpec(v)
		}
	}
	if p.Pricing.ChannelMultipliers != nil {
		out.Pricing.ChannelMultipliers = make(map[string]float64, len(p.Pricing.ChannelMultipliers))
		for k, v := range p.Pricing.ChannelMultipliers {
			out.Pricing.ChannelMultipliers[k] = v
		}
	}
	if p.Quota.AgyAutoSync != nil {
		v := *p.Quota.AgyAutoSync
		out.Quota.AgyAutoSync = &v
	}
	if p.Quota.AgySyncCooldownSec != nil {
		v := *p.Quota.AgySyncCooldownSec
		out.Quota.AgySyncCooldownSec = &v
	}
	if p.Update.CheckIntervalHours != nil {
		v := *p.Update.CheckIntervalHours
		out.Update.CheckIntervalHours = &v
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
