package config

import (
	"sort"
	"strings"
)

// PatchOp represents a minimal RFC 6901 JSON Pointer mutation (set or remove).
type PatchOp struct {
	Remove  bool
	Pointer string
	Value   any
}

// DiffProfile computes minimal deterministic PatchOps transforming base into draft.
func DiffProfile(base, draft Profile) []PatchOp {
	var ops []PatchOp
	diffProfileAt("", base, draft, false, &ops)
	return ops
}

func diffProfileAt(prefix string, base, draft Profile, inHostOverride bool, out *[]PatchOp) {
	if !inHostOverride {
		diffString(prefix+"/$schema", base.Schema, draft.Schema, out)
	}
	diffString(prefix+"/preset", base.Preset, draft.Preset, out)
	diffString(prefix+"/locale", base.Locale, draft.Locale, out)
	diffString(prefix+"/hudLocale", base.HUDLocale, draft.HUDLocale, out)

	// Layout
	if !rowsEqual(base.Layout.Rows, draft.Layout.Rows) {
		if len(draft.Layout.Rows) == 0 {
			*out = append(*out, PatchOp{Remove: true, Pointer: prefix + "/layout/rows"})
		} else {
			*out = append(*out, PatchOp{Pointer: prefix + "/layout/rows", Value: cloneRows(draft.Layout.Rows)})
		}
	}
	diffInt(prefix+"/layout/horizontalPadding", base.Layout.HorizontalPadding, draft.Layout.HorizontalPadding, out)
	diffOptInt(prefix+"/layout/paddingLeft", base.Layout.PaddingLeft, draft.Layout.PaddingLeft, out)
	diffOptInt(prefix+"/layout/paddingRight", base.Layout.PaddingRight, draft.Layout.PaddingRight, out)
	diffOptInt(prefix+"/layout/paddingTop", base.Layout.PaddingTop, draft.Layout.PaddingTop, out)
	diffOptInt(prefix+"/layout/rowGap", base.Layout.RowGap, draft.Layout.RowGap, out)
	diffString(prefix+"/layout/alignMode", base.Layout.AlignMode, draft.Layout.AlignMode, out)
	diffOptInt(prefix+"/layout/minGap", base.Layout.MinGap, draft.Layout.MinGap, out)
	diffString(prefix+"/layout/path/style", base.Layout.Path.Style, draft.Layout.Path.Style, out)
	diffOptInt(prefix+"/layout/path/depth", base.Layout.Path.Depth, draft.Layout.Path.Depth, out)
	diffOptInt(prefix+"/layout/path/maxLength", base.Layout.Path.MaxLength, draft.Layout.Path.MaxLength, out)
	diffInt(prefix+"/layout/narrow/breakpoint", base.Layout.Narrow.Breakpoint, draft.Layout.Narrow.Breakpoint, out)
	if !rowsEqual(base.Layout.Narrow.Rows, draft.Layout.Narrow.Rows) {
		if len(draft.Layout.Narrow.Rows) == 0 {
			*out = append(*out, PatchOp{Remove: true, Pointer: prefix + "/layout/narrow/rows"})
		} else {
			*out = append(*out, PatchOp{Pointer: prefix + "/layout/narrow/rows", Value: cloneRows(draft.Layout.Narrow.Rows)})
		}
	}
	if !hideSegmentsEqual(base.Layout.Narrow.HideSegments, draft.Layout.Narrow.HideSegments) {
		if draft.Layout.Narrow.HideSegments == nil {
			*out = append(*out, PatchOp{Remove: true, Pointer: prefix + "/layout/narrow/hideSegments"})
		} else {
			cp := make([]string, len(draft.Layout.Narrow.HideSegments))
			copy(cp, draft.Layout.Narrow.HideSegments)
			*out = append(*out, PatchOp{Pointer: prefix + "/layout/narrow/hideSegments", Value: cp})
		}
	}

	// Metrics
	diffMetricSpec(prefix+"/metrics/default", base.Metrics.Default, draft.Metrics.Default, out)
	modKeys := sortedUnionKeys(base.Metrics.Modules, draft.Metrics.Modules)
	for _, mod := range modKeys {
		bSpec, bOK := base.Metrics.Modules[mod]
		dSpec, dOK := draft.Metrics.Modules[mod]
		dEmpty := !dOK || isEmptyMetricSpec(dSpec)
		ptr := prefix + "/metrics/modules/" + escapePointerToken(mod)
		if dEmpty {
			if bOK {
				*out = append(*out, PatchOp{Remove: true, Pointer: ptr})
			}
			continue
		}
		if !bOK {
			bSpec = MetricDisplaySpec{}
		}
		diffMetricSpec(ptr, bSpec, dSpec, out)
	}

	// Theme
	diffString(prefix+"/theme/name", base.Theme.Name, draft.Theme.Name, out)
	diffString(prefix+"/theme/icons", base.Theme.Icons, draft.Theme.Icons, out)
	diffString(prefix+"/theme/separator", base.Theme.Separator, draft.Theme.Separator, out)
	diffString(prefix+"/theme/colors/ok", base.Theme.Colors.OK, draft.Theme.Colors.OK, out)
	diffString(prefix+"/theme/colors/warn", base.Theme.Colors.Warn, draft.Theme.Colors.Warn, out)
	diffString(prefix+"/theme/colors/critical", base.Theme.Colors.Critical, draft.Theme.Colors.Critical, out)
	diffString(prefix+"/theme/colors/model", base.Theme.Colors.Model, draft.Theme.Colors.Model, out)
	diffString(prefix+"/theme/colors/project", base.Theme.Colors.Project, draft.Theme.Colors.Project, out)
	diffString(prefix+"/theme/colors/git", base.Theme.Colors.Git, draft.Theme.Colors.Git, out)
	diffString(prefix+"/theme/colors/muted", base.Theme.Colors.Muted, draft.Theme.Colors.Muted, out)
	diffString(prefix+"/theme/colors/accent", base.Theme.Colors.Accent, draft.Theme.Colors.Accent, out)
	diffString(prefix+"/theme/colors/separator", base.Theme.Colors.Separator, draft.Theme.Colors.Separator, out)
	diffString(prefix+"/theme/colors/number", base.Theme.Colors.Number, draft.Theme.Colors.Number, out)

	// Thresholds
	diffFloat(prefix+"/thresholds/context/warn", base.Thresholds.Context.Warn, draft.Thresholds.Context.Warn, out)
	diffFloat(prefix+"/thresholds/context/critical", base.Thresholds.Context.Critical, draft.Thresholds.Context.Critical, out)
	diffFloat(prefix+"/thresholds/quota/warn", base.Thresholds.Quota.Warn, draft.Thresholds.Quota.Warn, out)
	diffFloat(prefix+"/thresholds/quota/critical", base.Thresholds.Quota.Critical, draft.Thresholds.Quota.Critical, out)
	diffFloat(prefix+"/thresholds/memory/warn", base.Thresholds.Memory.Warn, draft.Thresholds.Memory.Warn, out)
	diffFloat(prefix+"/thresholds/memory/critical", base.Thresholds.Memory.Critical, draft.Thresholds.Memory.Critical, out)

	// Context
	diffString(prefix+"/context/budgetMode", base.Context.BudgetMode, draft.Context.BudgetMode, out)

	// Cost
	diffBoolPtr(prefix+"/cost/enabled", base.Cost.Enabled, draft.Cost.Enabled, out)
	diffString(prefix+"/cost/currency", base.Cost.Currency, draft.Cost.Currency, out)
	diffFloat(prefix+"/cost/fxRateCNY", base.Cost.FXRateCNY, draft.Cost.FXRateCNY, out)
	diffBoolPtr(prefix+"/cost/showDaily", base.Cost.ShowDaily, draft.Cost.ShowDaily, out)
	diffBoolPtr(prefix+"/cost/showWeekly", base.Cost.ShowWeekly, draft.Cost.ShowWeekly, out)
	diffString(prefix+"/cost/source", base.Cost.Source, draft.Cost.Source, out)

	// Behavior
	diffOptInt(prefix+"/behavior/activityRetentionSec", base.Behavior.ActivityRetentionSec, draft.Behavior.ActivityRetentionSec, out)
	diffBoolPtr(prefix+"/behavior/offline", base.Behavior.Offline, draft.Behavior.Offline, out)
	diffBoolPtr(prefix+"/behavior/agyLocalDb", base.Behavior.AgyLocalDb, draft.Behavior.AgyLocalDb, out)

	// Pricing
	diffBoolPtr(prefix+"/pricing/autoRefresh", base.Pricing.AutoRefresh, draft.Pricing.AutoRefresh, out)
	diffOptInt(prefix+"/pricing/refreshHours", base.Pricing.RefreshHours, draft.Pricing.RefreshHours, out)
	ovKeys := sortedUnionKeys(base.Pricing.Overrides, draft.Pricing.Overrides)
	for _, model := range ovKeys {
		bOv, bOK := base.Pricing.Overrides[model]
		dOv, dOK := draft.Pricing.Overrides[model]
		dEmpty := !dOK || isEmptyPricingOverride(dOv)
		ptr := prefix + "/pricing/overrides/" + escapePointerToken(model)
		if dEmpty {
			if bOK {
				*out = append(*out, PatchOp{Remove: true, Pointer: ptr})
			}
			continue
		}
		if !bOK {
			bOv = PricingOverrideSpec{}
		}
		diffOptFloat64(ptr+"/input", bOv.Input, dOv.Input, out)
		diffOptFloat64(ptr+"/output", bOv.Output, dOv.Output, out)
		diffOptFloat64(ptr+"/cacheRead", bOv.CacheRead, dOv.CacheRead, out)
		diffOptFloat64(ptr+"/cacheWrite5m", bOv.CacheWrite5m, dOv.CacheWrite5m, out)
		diffOptFloat64(ptr+"/cacheWrite1h", bOv.CacheWrite1h, dOv.CacheWrite1h, out)
		diffOptInt64(ptr+"/contextWindow", bOv.ContextWindow, dOv.ContextWindow, out)
	}
	cmKeys := sortedUnionKeys(base.Pricing.ChannelMultipliers, draft.Pricing.ChannelMultipliers)
	for _, ch := range cmKeys {
		bVal, bOK := base.Pricing.ChannelMultipliers[ch]
		dVal, dOK := draft.Pricing.ChannelMultipliers[ch]
		ptr := prefix + "/pricing/channelMultipliers/" + escapePointerToken(ch)
		if !dOK {
			if bOK {
				*out = append(*out, PatchOp{Remove: true, Pointer: ptr})
			}
			continue
		}
		if !bOK || bVal != dVal {
			*out = append(*out, PatchOp{Pointer: ptr, Value: dVal})
		}
	}

	// Quota
	diffBoolPtr(prefix+"/quota/agyAutoSync", base.Quota.AgyAutoSync, draft.Quota.AgyAutoSync, out)
	diffOptInt(prefix+"/quota/agySyncCooldownSec", base.Quota.AgySyncCooldownSec, draft.Quota.AgySyncCooldownSec, out)

	// Update (top-level only)
	if !inHostOverride {
		diffString(prefix+"/update/mode", base.Update.Mode, draft.Update.Mode, out)
		diffOptInt(prefix+"/update/checkIntervalHours", base.Update.CheckIntervalHours, draft.Update.CheckIntervalHours, out)
	}

	// CustomSegments
	csKeys := sortedUnionKeys(base.CustomSegments, draft.CustomSegments)
	for _, name := range csKeys {
		bSeg, bOK := base.CustomSegments[name]
		dSeg, dOK := draft.CustomSegments[name]
		dEmpty := !dOK || isEmptyCustomSegment(dSeg)
		ptr := prefix + "/customSegments/" + escapePointerToken(name)
		if dEmpty {
			if bOK {
				*out = append(*out, PatchOp{Remove: true, Pointer: ptr})
			}
			continue
		}
		if !bOK {
			bSeg = CustomSegmentSpec{}
		}
		diffString(ptr+"/command", bSeg.Command, dSeg.Command, out)
		diffInt(ptr+"/timeoutMs", bSeg.TimeoutMs, dSeg.TimeoutMs, out)
		diffInt(ptr+"/cacheTTLMs", bSeg.CacheTTLMs, dSeg.CacheTTLMs, out)
		diffString(ptr+"/label", bSeg.Label, dSeg.Label, out)
	}

	// HostOverrides (single-level only; nested hostOverrides forbidden by schema/validator)
	if !inHostOverride {
		hostKeys := sortedUnionKeys(base.HostOverrides, draft.HostOverrides)
		for _, h := range hostKeys {
			bPtr, bOK := base.HostOverrides[h]
			dPtr, dOK := draft.HostOverrides[h]
			dEmpty := !dOK || dPtr == nil || isEmptyProfile(*dPtr)
			ptr := "/hostOverrides/" + escapePointerToken(h)
			if dEmpty {
				if bOK && bPtr != nil {
					*out = append(*out, PatchOp{Remove: true, Pointer: ptr})
				}
				continue
			}
			var bSub Profile
			if bOK && bPtr != nil {
				bSub = *bPtr
			}
			diffProfileAt(ptr, bSub, *dPtr, true, out)
		}
	}
}

func diffMetricSpec(prefix string, base, draft MetricDisplaySpec, out *[]PatchOp) {
	diffString(prefix+"/valueFormat", base.ValueFormat, draft.ValueFormat, out)
	diffString(prefix+"/barStyle", base.BarStyle, draft.BarStyle, out)
	diffInt(prefix+"/barWidth", base.BarWidth, draft.BarWidth, out)
	diffInt(prefix+"/narrowBarWidth", base.NarrowBarWidth, draft.NarrowBarWidth, out)
	diffString(prefix+"/barFilled", base.BarFilled, draft.BarFilled, out)
	diffString(prefix+"/barEmpty", base.BarEmpty, draft.BarEmpty, out)
}

func diffString(ptr, base, draft string, out *[]PatchOp) {
	if base == draft {
		return
	}
	if draft == "" {
		*out = append(*out, PatchOp{Remove: true, Pointer: ptr})
		return
	}
	*out = append(*out, PatchOp{Pointer: ptr, Value: draft})
}

func diffInt(ptr string, base, draft int, out *[]PatchOp) {
	if base == draft {
		return
	}
	if draft == 0 {
		*out = append(*out, PatchOp{Remove: true, Pointer: ptr})
		return
	}
	*out = append(*out, PatchOp{Pointer: ptr, Value: draft})
}

func diffFloat(ptr string, base, draft float64, out *[]PatchOp) {
	if base == draft {
		return
	}
	if draft == 0 {
		*out = append(*out, PatchOp{Remove: true, Pointer: ptr})
		return
	}
	*out = append(*out, PatchOp{Pointer: ptr, Value: draft})
}

func diffBoolPtr(ptr string, base, draft *bool, out *[]PatchOp) {
	if (base == nil && draft == nil) || (base != nil && draft != nil && *base == *draft) {
		return
	}
	if draft == nil {
		*out = append(*out, PatchOp{Remove: true, Pointer: ptr})
		return
	}
	*out = append(*out, PatchOp{Pointer: ptr, Value: *draft})
}

func diffOptInt(ptr string, base, draft *int, out *[]PatchOp) {
	if (base == nil && draft == nil) || (base != nil && draft != nil && *base == *draft) {
		return
	}
	if draft == nil {
		*out = append(*out, PatchOp{Remove: true, Pointer: ptr})
		return
	}
	*out = append(*out, PatchOp{Pointer: ptr, Value: *draft})
}

func diffOptInt64(ptr string, base, draft *int64, out *[]PatchOp) {
	if (base == nil && draft == nil) || (base != nil && draft != nil && *base == *draft) {
		return
	}
	if draft == nil {
		*out = append(*out, PatchOp{Remove: true, Pointer: ptr})
		return
	}
	*out = append(*out, PatchOp{Pointer: ptr, Value: *draft})
}

func diffOptFloat64(ptr string, base, draft *float64, out *[]PatchOp) {
	if (base == nil && draft == nil) || (base != nil && draft != nil && *base == *draft) {
		return
	}
	if draft == nil {
		*out = append(*out, PatchOp{Remove: true, Pointer: ptr})
		return
	}
	*out = append(*out, PatchOp{Pointer: ptr, Value: *draft})
}

func rowsEqual(a, b []RowSpec) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if !stringSliceEqual(a[i].Left, b[i].Left) || !stringSliceEqual(a[i].Right, b[i].Right) {
			return false
		}
	}
	return true
}

func stringSliceEqual(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func hideSegmentsEqual(a, b []string) bool {
	if (a == nil) != (b == nil) {
		return false
	}
	return stringSliceEqual(a, b)
}

func isEmptyMetricSpec(m MetricDisplaySpec) bool {
	return m.ValueFormat == "" &&
		m.BarStyle == "" &&
		m.BarWidth == 0 &&
		m.NarrowBarWidth == 0 &&
		m.BarFilled == "" &&
		m.BarEmpty == ""
}

func isEmptyCustomSegment(c CustomSegmentSpec) bool {
	return c.Command == "" && c.TimeoutMs == 0 && c.CacheTTLMs == 0 && c.Label == ""
}

func isEmptyPricingOverride(o PricingOverrideSpec) bool {
	return o.Input == nil && o.Output == nil && o.CacheRead == nil &&
		o.CacheWrite5m == nil && o.CacheWrite1h == nil && o.ContextWindow == nil
}

func isEmptyProfile(p Profile) bool {
	if p.Schema != "" || p.Preset != "" || p.Locale != "" || p.HUDLocale != "" {
		return false
	}
	if len(p.Layout.Rows) > 0 || p.Layout.HorizontalPadding != 0 ||
		p.Layout.PaddingLeft != nil || p.Layout.PaddingRight != nil || p.Layout.PaddingTop != nil ||
		p.Layout.RowGap != nil || p.Layout.AlignMode != "" || p.Layout.MinGap != nil ||
		p.Layout.Path.Style != "" || p.Layout.Path.Depth != nil || p.Layout.Path.MaxLength != nil ||
		p.Layout.Narrow.Breakpoint != 0 || len(p.Layout.Narrow.Rows) > 0 || p.Layout.Narrow.HideSegments != nil {
		return false
	}
	if !isEmptyMetricSpec(p.Metrics.Default) {
		return false
	}
	for _, spec := range p.Metrics.Modules {
		if !isEmptyMetricSpec(spec) {
			return false
		}
	}
	// Compare serialized theme fields only, ignoring json:"-" runtime markers.
	if p.Theme.Name != "" || p.Theme.Icons != "" || p.Theme.Separator != "" || p.Theme.Colors != (ColorPalette{}) ||
		p.Thresholds != (ThresholdsSpec{}) {
		return false
	}
	if p.Context.BudgetMode != "" {
		return false
	}
	if p.Cost.Enabled != nil || p.Cost.Currency != "" || p.Cost.FXRateCNY != 0 || p.Cost.ShowDaily != nil || p.Cost.ShowWeekly != nil || p.Cost.Source != "" {
		return false
	}
	if p.Behavior.ActivityRetentionSec != nil || p.Behavior.Offline != nil || p.Behavior.AgyLocalDb != nil {
		return false
	}
	if p.Pricing.AutoRefresh != nil || p.Pricing.RefreshHours != nil || len(p.Pricing.ChannelMultipliers) > 0 {
		return false
	}
	for _, ov := range p.Pricing.Overrides {
		if !isEmptyPricingOverride(ov) {
			return false
		}
	}
	if p.Quota.AgyAutoSync != nil || p.Quota.AgySyncCooldownSec != nil {
		return false
	}
	if p.Update.Mode != "" || p.Update.CheckIntervalHours != nil {
		return false
	}
	for _, seg := range p.CustomSegments {
		if !isEmptyCustomSegment(seg) {
			return false
		}
	}
	for _, sub := range p.HostOverrides {
		if sub != nil && !isEmptyProfile(*sub) {
			return false
		}
	}
	return true
}

func escapePointerToken(token string) string {
	esc := strings.ReplaceAll(token, "~", "~0")
	return strings.ReplaceAll(esc, "/", "~1")
}

func sortedUnionKeys[V any](a, b map[string]V) []string {
	if len(a) == 0 && len(b) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(a)+len(b))
	for k := range a {
		seen[k] = struct{}{}
	}
	for k := range b {
		seen[k] = struct{}{}
	}
	out := make([]string, 0, len(seen))
	for k := range seen {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
