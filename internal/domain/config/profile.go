package config

import (
	"encoding/json"
	"strings"
)

// ColorPalette defines semantic color tokens supporting ANSI 16 names, 256 indices, or #RRGGBB.
type ColorPalette struct {
	OK        string `json:"ok,omitempty"`
	Warn      string `json:"warn,omitempty"`
	Critical  string `json:"critical,omitempty"`
	Model     string `json:"model,omitempty"`
	Project   string `json:"project,omitempty"`
	Git       string `json:"git,omitempty"`
	Muted     string `json:"muted,omitempty"`
	Accent    string `json:"accent,omitempty"`
	Separator string `json:"separator,omitempty"`
	Number    string `json:"number,omitempty"`
}

// ThemeSpec controls icon sets, separators, and color slots.
type ThemeSpec struct {
	Icons     string       `json:"icons,omitempty"` // "nerd" | "unicode" | "ascii"
	Separator string       `json:"separator,omitempty"`
	Colors    ColorPalette `json:"colors,omitempty"`
}

// MetricDisplaySpec controls orthogonal value format and progress bar style.
type MetricDisplaySpec struct {
	ValueFormat    string `json:"valueFormat,omitempty"` // "percent" | "fraction" | "both" | "none"
	BarStyle       string `json:"barStyle,omitempty"`    // "none" | "bar" | "blocks" | "squares"
	BarWidth       int    `json:"barWidth,omitempty"`
	NarrowBarWidth int    `json:"narrowBarWidth,omitempty"`
	BarFilled      string `json:"barFilled,omitempty"`
	BarEmpty       string `json:"barEmpty,omitempty"`
}

// MetricsConfig holds global default and per-module metric display overrides.
type MetricsConfig struct {
	Default MetricDisplaySpec            `json:"default,omitempty"`
	Modules map[string]MetricDisplaySpec `json:"modules,omitempty"`
}

// RowSpec defines a 2D row with left-aligned and right-aligned segment IDs.
// UnmarshalJSON also supports string-array shorthand ["status", "model"] equivalent to {left: [...]}.
type RowSpec struct {
	Left  []string `json:"left,omitempty"`
	Right []string `json:"right,omitempty"`
}

// UnmarshalJSON supports both object form {"left":[...],"right":[...]} and shorthand array ["a","b"].
func (r *RowSpec) UnmarshalJSON(data []byte) error {
	var arr []string
	if err := json.Unmarshal(data, &arr); err == nil {
		r.Left = arr
		r.Right = nil
		return nil
	}
	type alias RowSpec
	var obj alias
	if err := json.Unmarshal(data, &obj); err != nil {
		return err
	}
	*r = RowSpec(obj)
	return nil
}

// NarrowSpec configures narrow viewport overrides below Breakpoint columns.
type NarrowSpec struct {
	Breakpoint   int       `json:"breakpoint,omitempty"`
	Rows         []RowSpec `json:"rows,omitempty"`
	HideSegments []string  `json:"hideSegments,omitempty"`
}

// LayoutSpec configures rows, narrow fallback, and horizontal padding.
type LayoutSpec struct {
	Rows              []RowSpec  `json:"rows,omitempty"`
	Narrow            NarrowSpec `json:"narrow,omitempty"`
	HorizontalPadding int        `json:"horizontalPadding,omitempty"`
}

// ThresholdPair holds warning and critical percentage boundaries.
type ThresholdPair struct {
	Warn     float64 `json:"warn,omitempty"`
	Critical float64 `json:"critical,omitempty"`
}

// ThresholdsSpec configures warning and critical thresholds per module.
type ThresholdsSpec struct {
	Context ThresholdPair `json:"context,omitempty"`
	Quota   ThresholdPair `json:"quota,omitempty"`
	Memory  ThresholdPair `json:"memory,omitempty"`
}

// CostSpec configures currency, pricing source mode, and daily/weekly ledger display.
type CostSpec struct {
	Currency   string  `json:"currency,omitempty"` // "$" | "¥" | "both"
	FXRateCNY  float64 `json:"fxRateCNY,omitempty"`
	ShowDaily  *bool   `json:"showDaily,omitempty"`
	ShowWeekly *bool   `json:"showWeekly,omitempty"`
	Source     string  `json:"source,omitempty"` // "" | "auto" | "catalog" | "host"
}

// BehaviorSpec configures runtime HUD behavior such as transient activity retention and offline mode.
type BehaviorSpec struct {
	ActivityRetentionSec *int  `json:"activityRetentionSec,omitempty"`
	Offline              *bool `json:"offline,omitempty"`
}

// PricingOverrideSpec configures per-model price overrides (USD/1M) and an independent context window override.
type PricingOverrideSpec struct {
	Input         *float64 `json:"input,omitempty"`
	Output        *float64 `json:"output,omitempty"`
	CacheRead     *float64 `json:"cacheRead,omitempty"`
	CacheWrite5m  *float64 `json:"cacheWrite5m,omitempty"`
	CacheWrite1h  *float64 `json:"cacheWrite1h,omitempty"`
	ContextWindow *int64   `json:"contextWindow,omitempty"`
}

// PricingSpec configures background pricing catalog refresh, model overrides, and channel multipliers.
type PricingSpec struct {
	AutoRefresh        *bool                          `json:"autoRefresh,omitempty"`
	RefreshHours       *int                           `json:"refreshHours,omitempty"`
	Overrides          map[string]PricingOverrideSpec `json:"overrides,omitempty"`
	ChannelMultipliers map[string]float64             `json:"channelMultipliers,omitempty"`
}

// QuotaSpec configures subscription quota background sync policy and cooldown.
type QuotaSpec struct {
	AgyAutoSync        *bool `json:"agyAutoSync,omitempty"`
	AgySyncCooldownSec *int  `json:"agySyncCooldownSec,omitempty"`
}

const (
	// DefaultActivityRetentionSec is the default post-completion transient activity retention window in seconds.
	DefaultActivityRetentionSec = 5
	// DefaultPricingRefreshHours is the default background pricing catalog refresh interval in hours.
	DefaultPricingRefreshHours = 24
	// DefaultAgySyncCooldownSec is the default minimum cooldown between Agy quota sync calls in seconds.
	DefaultAgySyncCooldownSec = 90
)

// CustomSegmentSpec defines a user-global custom command segment.
type CustomSegmentSpec struct {
	Command    string `json:"command,omitempty"`
	TimeoutMs  int    `json:"timeoutMs,omitempty"`
	CacheTTLMs int    `json:"cacheTTLMs,omitempty"`
	Label      string `json:"label,omitempty"`
}

// Profile is the configuration aggregate for agent-hud rendering.
type Profile struct {
	Schema         string                       `json:"$schema,omitempty"`
	Preset         string                       `json:"preset,omitempty"`
	Locale         string                       `json:"locale,omitempty"`
	HUDLocale      string                       `json:"hudLocale,omitempty"`
	Layout         LayoutSpec                   `json:"layout,omitempty"`
	Metrics        MetricsConfig                `json:"metrics,omitempty"`
	Theme          ThemeSpec                    `json:"theme,omitempty"`
	Thresholds     ThresholdsSpec               `json:"thresholds,omitempty"`
	Cost           CostSpec                     `json:"cost,omitempty"`
	Behavior       BehaviorSpec                 `json:"behavior,omitempty"`
	Pricing        PricingSpec                  `json:"pricing,omitempty"`
	Quota          QuotaSpec                    `json:"quota,omitempty"`
	CustomSegments map[string]CustomSegmentSpec `json:"customSegments,omitempty"`
	HostOverrides  map[string]*Profile          `json:"hostOverrides,omitempty"`
}

// DefaultTheme returns the default ANSI 16-color semantic theme.
func DefaultTheme() ThemeSpec {
	return ThemeSpec{
		Icons:     "unicode",
		Separator: " │ ",
		Colors: ColorPalette{
			OK:        "bright_green",
			Warn:      "bright_yellow",
			Critical:  "bright_red",
			Model:     "bright_blue",
			Project:   "cyan",
			Git:       "magenta",
			Muted:     "248",
			Accent:    "bright_cyan",
			Separator: "242",
			Number:    "bright_white",
		},
	}
}

// DefaultThresholds returns default context (60/85), quota (60/90), and memory (75/90) thresholds.
func DefaultThresholds() ThresholdsSpec {
	return ThresholdsSpec{
		Context: ThresholdPair{Warn: 60, Critical: 85},
		Quota:   ThresholdPair{Warn: 60, Critical: 90},
		Memory:  ThresholdPair{Warn: 75, Critical: 90},
	}
}

// DefaultMetricDisplaySpec returns the default orthogonal metric display configuration.
func DefaultMetricDisplaySpec() MetricDisplaySpec {
	return MetricDisplaySpec{
		ValueFormat:    "both",
		BarStyle:       "bar",
		BarWidth:       10,
		NarrowBarWidth: 5,
	}
}

// NarrowBreakpoint returns the effective narrow column breakpoint (defaults to 100).
func (p Profile) NarrowBreakpoint() int {
	if p.Layout.Narrow.Breakpoint > 0 {
		return p.Layout.Narrow.Breakpoint
	}
	return 100
}

// IsNarrow reports whether widthBudget falls below the configured narrow breakpoint.
func (p Profile) IsNarrow(widthBudget int) bool {
	return widthBudget > 0 && widthBudget < p.NarrowBreakpoint()
}

// MetricSpecFor merges module-specific metric overrides on top of global defaults.
func (p Profile) MetricSpecFor(moduleID string) MetricDisplaySpec {
	spec := DefaultMetricDisplaySpec()
	spec = mergeMetricSpec(spec, p.Metrics.Default)
	if p.Metrics.Modules != nil {
		if mod, ok := p.Metrics.Modules[moduleID]; ok {
			spec = mergeMetricSpec(spec, mod)
		}
	}
	return spec
}

func mergeMetricSpec(base, over MetricDisplaySpec) MetricDisplaySpec {
	if over.ValueFormat != "" {
		base.ValueFormat = over.ValueFormat
	}
	if over.BarStyle != "" {
		base.BarStyle = over.BarStyle
	}
	if over.BarWidth > 0 {
		base.BarWidth = over.BarWidth
	}
	if over.NarrowBarWidth > 0 {
		base.NarrowBarWidth = over.NarrowBarWidth
	}
	if over.BarFilled != "" {
		base.BarFilled = over.BarFilled
	}
	if over.BarEmpty != "" {
		base.BarEmpty = over.BarEmpty
	}
	return base
}

// EffectiveTheme returns a complete ThemeSpec filled with defaults where unset.
func (p Profile) EffectiveTheme() ThemeSpec {
	t := DefaultTheme()
	if p.Theme.Icons != "" {
		t.Icons = p.Theme.Icons
	}
	if p.Theme.Separator != "" {
		t.Separator = p.Theme.Separator
	} else if strings.EqualFold(t.Icons, "ascii") {
		t.Separator = " | "
	}
	c := p.Theme.Colors
	if c.OK != "" {
		t.Colors.OK = c.OK
	}
	if c.Warn != "" {
		t.Colors.Warn = c.Warn
	}
	if c.Critical != "" {
		t.Colors.Critical = c.Critical
	}
	if c.Model != "" {
		t.Colors.Model = c.Model
	}
	if c.Project != "" {
		t.Colors.Project = c.Project
	}
	if c.Git != "" {
		t.Colors.Git = c.Git
	}
	if c.Muted != "" {
		t.Colors.Muted = c.Muted
	}
	if c.Accent != "" {
		t.Colors.Accent = c.Accent
	}
	if c.Separator != "" {
		t.Colors.Separator = c.Separator
	}
	if c.Number != "" {
		t.Colors.Number = c.Number
	}
	return t
}

// EffectiveThresholds fills unset thresholds with defaults.
func (p Profile) EffectiveThresholds() ThresholdsSpec {
	t := DefaultThresholds()
	if p.Thresholds.Context.Warn > 0 {
		t.Context.Warn = p.Thresholds.Context.Warn
	}
	if p.Thresholds.Context.Critical > 0 {
		t.Context.Critical = p.Thresholds.Context.Critical
	}
	if p.Thresholds.Quota.Warn > 0 {
		t.Quota.Warn = p.Thresholds.Quota.Warn
	}
	if p.Thresholds.Quota.Critical > 0 {
		t.Quota.Critical = p.Thresholds.Quota.Critical
	}
	if p.Thresholds.Memory.Warn > 0 {
		t.Memory.Warn = p.Thresholds.Memory.Warn
	}
	if p.Thresholds.Memory.Critical > 0 {
		t.Memory.Critical = p.Thresholds.Memory.Critical
	}
	return t
}

// ShowDailyEnabled reports whether daily cost ledger display is enabled (default true).
func (p Profile) ShowDailyEnabled() bool {
	if p.Cost.ShowDaily == nil {
		return true
	}
	return *p.Cost.ShowDaily
}

// ShowWeeklyEnabled reports whether weekly cost ledger display is enabled (default false).
func (p Profile) ShowWeeklyEnabled() bool {
	if p.Cost.ShowWeekly == nil {
		return false
	}
	return *p.Cost.ShowWeekly
}

// ActivityRetentionSecValue returns the effective transient activity retention window in seconds
// (defaults to 5 when unset; explicit 0 disables post-completion retention).
func (p Profile) ActivityRetentionSecValue() int {
	if p.Behavior.ActivityRetentionSec == nil {
		return DefaultActivityRetentionSec
	}
	return *p.Behavior.ActivityRetentionSec
}

// OfflineEnabled reports whether offline mode is enabled in this profile (default false).
func (p Profile) OfflineEnabled() bool {
	return p.Behavior.Offline != nil && *p.Behavior.Offline
}

// CostSourceValue returns the effective cost source preference ("auto" when unset).
func (p Profile) CostSourceValue() string {
	if strings.TrimSpace(p.Cost.Source) == "" {
		return "auto"
	}
	return strings.TrimSpace(p.Cost.Source)
}

// PricingAutoRefreshEnabled reports whether background pricing catalog refresh is allowed (default true).
func (p Profile) PricingAutoRefreshEnabled() bool {
	if p.Pricing.AutoRefresh == nil {
		return true
	}
	return *p.Pricing.AutoRefresh
}

// PricingRefreshHoursValue returns the effective pricing catalog refresh interval in hours (default 24).
func (p Profile) PricingRefreshHoursValue() int {
	if p.Pricing.RefreshHours == nil || *p.Pricing.RefreshHours <= 0 {
		return DefaultPricingRefreshHours
	}
	return *p.Pricing.RefreshHours
}

// AgyAutoSyncEnabled reports whether background Agy subscription quota sync is allowed (default true).
func (p Profile) AgyAutoSyncEnabled() bool {
	if p.Quota.AgyAutoSync == nil {
		return true
	}
	return *p.Quota.AgyAutoSync
}

// AgySyncCooldownSecValue returns the effective Agy sync cooldown in seconds (default 90).
func (p Profile) AgySyncCooldownSecValue() int {
	if p.Quota.AgySyncCooldownSec == nil || *p.Quota.AgySyncCooldownSec <= 0 {
		return DefaultAgySyncCooldownSec
	}
	return *p.Quota.AgySyncCooldownSec
}

// EffectiveRows computes the active 2D row layout for the given host and terminal width.
func (p Profile) EffectiveRows(hostID string, widthBudget int) []RowSpec {
	eff := p.WithHostOverride(hostID)

	rows := eff.Layout.Rows
	if len(rows) == 0 {
		presetName := eff.Preset
		if presetName == "" {
			presetName = "full"
		}
		if base, err := PresetProfile(presetName); err == nil {
			rows = base.Layout.Rows
		}
	}

	if !eff.IsNarrow(widthBudget) {
		return cloneRows(rows)
	}

	if len(eff.Layout.Narrow.Rows) > 0 {
		rows = eff.Layout.Narrow.Rows
	}
	hidden := make(map[string]struct{}, len(eff.Layout.Narrow.HideSegments))
	for _, id := range eff.Layout.Narrow.HideSegments {
		hidden[strings.TrimSpace(id)] = struct{}{}
	}
	if len(hidden) == 0 {
		return cloneRows(rows)
	}

	out := make([]RowSpec, 0, len(rows))
	for _, r := range rows {
		nr := RowSpec{
			Left:  filterSegments(r.Left, hidden),
			Right: filterSegments(r.Right, hidden),
		}
		if len(nr.Left) > 0 || len(nr.Right) > 0 {
			out = append(out, nr)
		}
	}
	return out
}

// WithHostOverride returns a profile with hostOverrides[hostID] overlaid across all fields.
func (p Profile) WithHostOverride(hostID string) Profile {
	if hostID == "" || len(p.HostOverrides) == 0 {
		return p
	}
	over, ok := p.HostOverrides[hostID]
	if !ok || over == nil {
		return p
	}
	out := cloneProfile(p)
	if over.Preset != "" {
		out.Preset = over.Preset
		if base, err := PresetProfile(over.Preset); err == nil && len(over.Layout.Rows) == 0 {
			out.Layout.Rows = cloneRows(base.Layout.Rows)
		}
	}
	if over.Locale != "" {
		out.Locale = over.Locale
	}
	if over.HUDLocale != "" {
		out.HUDLocale = over.HUDLocale
	}
	if len(over.Layout.Rows) > 0 {
		out.Layout.Rows = cloneRows(over.Layout.Rows)
	}
	if over.Layout.Narrow.Breakpoint > 0 {
		out.Layout.Narrow.Breakpoint = over.Layout.Narrow.Breakpoint
	}
	if len(over.Layout.Narrow.Rows) > 0 {
		out.Layout.Narrow.Rows = cloneRows(over.Layout.Narrow.Rows)
	}
	if over.Layout.Narrow.HideSegments != nil {
		out.Layout.Narrow.HideSegments = cloneStringSlice(over.Layout.Narrow.HideSegments)
	}
	if over.Layout.HorizontalPadding > 0 {
		out.Layout.HorizontalPadding = over.Layout.HorizontalPadding
	}
	// Metrics
	out.Metrics.Default = mergeMetricSpec(out.Metrics.Default, over.Metrics.Default)
	if len(over.Metrics.Modules) > 0 {
		if out.Metrics.Modules == nil {
			out.Metrics.Modules = make(map[string]MetricDisplaySpec, len(over.Metrics.Modules))
		}
		for mod, spec := range over.Metrics.Modules {
			out.Metrics.Modules[mod] = mergeMetricSpec(out.Metrics.Modules[mod], spec)
		}
	}
	// Theme
	if over.Theme.Icons != "" {
		out.Theme.Icons = over.Theme.Icons
	}
	if over.Theme.Separator != "" {
		out.Theme.Separator = over.Theme.Separator
	}
	mergeColors(&out.Theme.Colors, over.Theme.Colors)
	// Thresholds
	mergeThresholds(&out.Thresholds, over.Thresholds)
	// Cost
	if over.Cost.Currency != "" {
		out.Cost.Currency = over.Cost.Currency
	}
	if over.Cost.FXRateCNY > 0 {
		out.Cost.FXRateCNY = over.Cost.FXRateCNY
	}
	if over.Cost.ShowDaily != nil {
		v := *over.Cost.ShowDaily
		out.Cost.ShowDaily = &v
	}
	if over.Cost.ShowWeekly != nil {
		v := *over.Cost.ShowWeekly
		out.Cost.ShowWeekly = &v
	}
	if over.Cost.Source != "" {
		out.Cost.Source = over.Cost.Source
	}
	// Behavior
	if over.Behavior.ActivityRetentionSec != nil {
		v := *over.Behavior.ActivityRetentionSec
		out.Behavior.ActivityRetentionSec = &v
	}
	if over.Behavior.Offline != nil {
		v := *over.Behavior.Offline
		out.Behavior.Offline = &v
	}
	// Pricing
	mergePricingSpec(&out.Pricing, over.Pricing)
	// Quota
	mergeQuotaSpec(&out.Quota, over.Quota)
	// Global host-specific CustomSegments (workspace customSegments are already stripped during load).
	if len(over.CustomSegments) > 0 {
		if out.CustomSegments == nil {
			out.CustomSegments = make(map[string]CustomSegmentSpec, len(over.CustomSegments))
		}
		for k, v := range over.CustomSegments {
			out.CustomSegments[k] = v
		}
	}
	return out
}

func cloneStringSlice(src []string) []string {
	if src == nil {
		return nil
	}
	dst := make([]string, len(src))
	copy(dst, src)
	return dst
}

// CloneProfile returns a deep copy of Profile preserving non-nil empty HideSegments.
func CloneProfile(p Profile) Profile {
	return cloneProfile(p)
}

func cloneRows(rows []RowSpec) []RowSpec {
	out := make([]RowSpec, len(rows))
	for i, r := range rows {
		out[i] = RowSpec{
			Left:  append([]string(nil), r.Left...),
			Right: append([]string(nil), r.Right...),
		}
	}
	return out
}

func filterSegments(ids []string, hidden map[string]struct{}) []string {
	if len(ids) == 0 {
		return nil
	}
	var out []string
	for _, id := range ids {
		if _, skip := hidden[id]; !skip {
			out = append(out, id)
		}
	}
	return out
}
