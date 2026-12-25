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

// ThemeSpec controls built-in theme presets, icon sets, separators, and color slots.
type ThemeSpec struct {
	Name           string            `json:"name,omitempty"`
	Icons          string            `json:"icons,omitempty"` // "nerd" | "unicode" | "ascii"
	Separator      string            `json:"separator,omitempty"`
	Colors         ColorPalette      `json:"colors,omitempty"`
	ExplicitName   bool              `json:"-"`
	ExplicitColors ColorOverrideMask `json:"-"`
	Capsule        bool              `json:"-"`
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

// PathSpec configures smart project path formatting and dynamic compression limits.
type PathSpec struct {
	Style     string `json:"style,omitempty"`     // "basename" | "tail" | "fish" | "full"
	Depth     *int   `json:"depth,omitempty"`     // 1..10, default 2
	MaxLength *int   `json:"maxLength,omitempty"` // 8..120, default 24
}

// LayoutSpec configures rows, narrow fallback, margins, alignment, and smart path display.
type LayoutSpec struct {
	Rows              []RowSpec  `json:"rows,omitempty"`
	Narrow            NarrowSpec `json:"narrow,omitempty"`
	HorizontalPadding int        `json:"horizontalPadding,omitempty"`
	PaddingLeft       *int       `json:"paddingLeft,omitempty"`
	PaddingRight      *int       `json:"paddingRight,omitempty"`
	PaddingTop        *int       `json:"paddingTop,omitempty"`
	RowGap            *int       `json:"rowGap,omitempty"`
	AlignMode         string     `json:"alignMode,omitempty"` // "between" | "flow"
	MinGap            *int       `json:"minGap,omitempty"`
	Path              PathSpec   `json:"path,omitempty"`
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

// UpdateSpec configures background silent self-update behavior and check interval.
type UpdateSpec struct {
	Mode               string `json:"mode,omitempty"`               // "auto" | "notify" | "off"
	CheckIntervalHours *int   `json:"checkIntervalHours,omitempty"` // 1..168, default 24
}

const (
	// DefaultActivityRetentionSec is the default post-completion transient activity retention window in seconds.
	DefaultActivityRetentionSec = 5
	// DefaultPricingRefreshHours is the default background pricing catalog refresh interval in hours.
	DefaultPricingRefreshHours = 24
	// DefaultAgySyncCooldownSec is the default minimum cooldown between Agy quota sync calls in seconds.
	DefaultAgySyncCooldownSec = 90
	// DefaultUpdateMode is the default background update mode ("auto").
	DefaultUpdateMode = "auto"
	// DefaultUpdateCheckIntervalHours is the default background update check interval in hours (24).
	DefaultUpdateCheckIntervalHours = 24
	// DefaultPaddingLeft is the default left outer margin in terminal columns.
	DefaultPaddingLeft = 2
	// DefaultPaddingRight is the default right outer margin in terminal columns.
	DefaultPaddingRight = 2
	// DefaultPaddingTop is the default number of blank lines above the HUD.
	DefaultPaddingTop = 0
	// DefaultRowGap is the default number of blank lines between HUD rows.
	DefaultRowGap = 0
	// DefaultAlignMode is the default horizontal row alignment mode.
	DefaultAlignMode = "between"
	// DefaultMinGap is the default minimum column gap between left and right groups in "between" mode.
	DefaultMinGap = 4
	// DefaultPathStyle is the default smart project path style.
	DefaultPathStyle = "fish"
	// DefaultPathDepth is the default trailing directory depth for "tail" path style.
	DefaultPathDepth = 2
	// DefaultPathMaxLength is the default maximum visible column budget for the project path.
	DefaultPathMaxLength = 24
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
	Schema               string                       `json:"$schema,omitempty"`
	Preset               string                       `json:"preset,omitempty"`
	Locale               string                       `json:"locale,omitempty"`
	HUDLocale            string                       `json:"hudLocale,omitempty"`
	Layout               LayoutSpec                   `json:"layout,omitempty"`
	Metrics              MetricsConfig                `json:"metrics,omitempty"`
	Theme                ThemeSpec                    `json:"theme,omitempty"`
	Thresholds           ThresholdsSpec               `json:"thresholds,omitempty"`
	Cost                 CostSpec                     `json:"cost,omitempty"`
	Behavior             BehaviorSpec                 `json:"behavior,omitempty"`
	Pricing              PricingSpec                  `json:"pricing,omitempty"`
	Quota                QuotaSpec                    `json:"quota,omitempty"`
	Update               UpdateSpec                   `json:"update,omitempty"`
	CustomSegments       map[string]CustomSegmentSpec `json:"customSegments,omitempty"`
	HostOverrides        map[string]*Profile          `json:"hostOverrides,omitempty"`
	PiPaddingTopExplicit bool                         `json:"-"`
}

// DefaultTheme returns the built-in R5 default TrueColor theme.
func DefaultTheme() ThemeSpec {
	t, _ := ThemePreset("default")
	return t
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

// EffectiveTheme returns a complete ThemeSpec filled with the selected built-in preset
// and explicit override markers (ExplicitName and ExplicitColors) without mutating p.
func (p Profile) EffectiveTheme() ThemeSpec {
	var t ThemeSpec
	explicitName := p.Theme.ExplicitName
	if p.Theme.Name != "" {
		if preset, ok := ThemePreset(p.Theme.Name); ok {
			t = preset
		} else {
			t = DefaultTheme()
		}
		explicitName = true
	} else {
		t = DefaultTheme()
	}
	t.ExplicitName = explicitName
	if p.Theme.Icons != "" {
		t.Icons = p.Theme.Icons
	}
	if p.Theme.Separator != "" {
		t.Separator = p.Theme.Separator
	} else if strings.EqualFold(t.Icons, "ascii") {
		t.Separator = " | "
	}
	mask := p.Theme.ExplicitColors
	c := p.Theme.Colors
	if c.OK != "" {
		t.Colors.OK = c.OK
		mask.Set("ok")
	}
	if c.Warn != "" {
		t.Colors.Warn = c.Warn
		mask.Set("warn")
	}
	if c.Critical != "" {
		t.Colors.Critical = c.Critical
		mask.Set("critical")
	}
	if c.Model != "" {
		t.Colors.Model = c.Model
		mask.Set("model")
	}
	if c.Project != "" {
		t.Colors.Project = c.Project
		mask.Set("project")
	}
	if c.Git != "" {
		t.Colors.Git = c.Git
		mask.Set("git")
	}
	if c.Muted != "" {
		t.Colors.Muted = c.Muted
		mask.Set("muted")
	}
	if c.Accent != "" {
		t.Colors.Accent = c.Accent
		mask.Set("accent")
	}
	if c.Separator != "" {
		t.Colors.Separator = c.Separator
		mask.Set("separator")
	}
	if c.Number != "" {
		t.Colors.Number = c.Number
		mask.Set("number")
	}
	t.ExplicitColors = mask
	return t
}

// EffectivePaddingLeft returns the resolved left margin (explicit > legacy horizontalPadding > 2).
func (p Profile) EffectivePaddingLeft() int {
	if p.Layout.PaddingLeft != nil {
		return *p.Layout.PaddingLeft
	}
	if p.Layout.HorizontalPadding > 0 {
		return p.Layout.HorizontalPadding
	}
	return DefaultPaddingLeft
}

// EffectivePaddingRight returns the resolved right margin (explicit > legacy horizontalPadding > 2).
func (p Profile) EffectivePaddingRight() int {
	if p.Layout.PaddingRight != nil {
		return *p.Layout.PaddingRight
	}
	if p.Layout.HorizontalPadding > 0 {
		return p.Layout.HorizontalPadding
	}
	return DefaultPaddingRight
}

// EffectivePaddingTop returns the resolved top blank lines count (default 0).
func (p Profile) EffectivePaddingTop() int {
	if p.Layout.PaddingTop != nil {
		return *p.Layout.PaddingTop
	}
	return DefaultPaddingTop
}

// EffectiveRowGap returns the resolved blank lines between HUD rows (default 0).
func (p Profile) EffectiveRowGap() int {
	if p.Layout.RowGap != nil {
		return *p.Layout.RowGap
	}
	return DefaultRowGap
}

// EffectiveAlignMode returns the resolved row alignment mode ("between" or "flow", default "between").
func (p Profile) EffectiveAlignMode() string {
	if p.Layout.AlignMode == "flow" || p.Layout.AlignMode == "between" {
		return p.Layout.AlignMode
	}
	return DefaultAlignMode
}

// EffectiveMinGap returns the resolved minimum column gap in "between" mode (default 4).
func (p Profile) EffectiveMinGap() int {
	if p.Layout.MinGap != nil {
		return *p.Layout.MinGap
	}
	return DefaultMinGap
}

// EffectivePathStyle returns the resolved smart path formatting style (default "fish").
func (p Profile) EffectivePathStyle() string {
	switch p.Layout.Path.Style {
	case "basename", "tail", "fish", "full":
		return p.Layout.Path.Style
	default:
		return DefaultPathStyle
	}
}

// EffectivePathDepth returns the resolved tail depth (default 2).
func (p Profile) EffectivePathDepth() int {
	if p.Layout.Path.Depth != nil {
		return *p.Layout.Path.Depth
	}
	return DefaultPathDepth
}

// EffectivePathMaxLength returns the resolved maximum path width budget (default 24).
func (p Profile) EffectivePathMaxLength() int {
	if p.Layout.Path.MaxLength != nil {
		return *p.Layout.Path.MaxLength
	}
	return DefaultPathMaxLength
}

// EffectivePathSpec returns a populated PathSpec with all default values filled.
func (p Profile) EffectivePathSpec() PathSpec {
	depth := p.EffectivePathDepth()
	maxLen := p.EffectivePathMaxLength()
	return PathSpec{
		Style:     p.EffectivePathStyle(),
		Depth:     &depth,
		MaxLength: &maxLen,
	}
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

// UpdateModeValue returns the effective update mode ("auto" when unset).
func (p Profile) UpdateModeValue() string {
	switch strings.TrimSpace(p.Update.Mode) {
	case "auto", "notify", "off":
		return strings.TrimSpace(p.Update.Mode)
	default:
		return DefaultUpdateMode
	}
}

// UpdateCheckIntervalHoursValue returns the effective update check interval in hours (default 24).
func (p Profile) UpdateCheckIntervalHoursValue() int {
	if p.Update.CheckIntervalHours == nil || *p.Update.CheckIntervalHours <= 0 {
		return DefaultUpdateCheckIntervalHours
	}
	return *p.Update.CheckIntervalHours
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

// ResolveForHost expands hostOverrides[hostID] once in strict precedence order
// (preset -> global -> workspace -> hostOverride), records PiPaddingTopExplicit when
// hostOverrides["pi"].layout.paddingTop was explicitly set, and clears HostOverrides
// so subsequent CLI overlays and repeated calls remain idempotent.
func ResolveForHost(base Profile, hostID string) Profile {
	piExplicit := base.PiPaddingTopExplicit
	if hostID == "pi" {
		if ov, ok := base.HostOverrides["pi"]; ok && ov != nil && ov.Layout.PaddingTop != nil {
			piExplicit = true
		}
	}
	out := base.WithHostOverride(hostID)
	out = cloneProfile(out)
	out.HostOverrides = nil
	out.PiPaddingTopExplicit = piExplicit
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
	overlayProfileFields(&out, *over)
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
