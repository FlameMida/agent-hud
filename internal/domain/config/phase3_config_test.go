package config_test

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/FlameMida/agent-hud/internal/domain/config"
	"github.com/FlameMida/agent-hud/schemas"
)

func TestBuiltinThemesSixPalettesAndExplicitOverrideMask(t *testing.T) {
	wantOrder := []string{"default", "tokyo-night", "catppuccin-mocha", "nord", "minimal-mono", "capsule"}
	if got := config.ThemeNames(); !reflect.DeepEqual(got, wantOrder) {
		t.Fatalf("ThemeNames() = %v, want %v", got, wantOrder)
	}

	wantPalettes := map[string]config.ColorPalette{
		"default": {
			OK: "#9ece6a", Warn: "#e0af68", Critical: "#f7768e",
			Model: "#7aa2f7", Project: "#73daca", Git: "#bb9af7",
			Muted: "#8b95b5", Accent: "#7dcfff", Separator: "#454e6b", Number: "#eef2ff",
		},
		"tokyo-night": {
			OK: "#9ece6a", Warn: "#e0af68", Critical: "#f7768e",
			Model: "#7aa2f7", Project: "#7dcfff", Git: "#bb9af7",
			Muted: "#787c99", Accent: "#2ac3de", Separator: "#3b4261", Number: "#c0caf5",
		},
		"catppuccin-mocha": {
			OK: "#a6e3a1", Warn: "#f9e2af", Critical: "#f38ba8",
			Model: "#cba6f7", Project: "#94e2d5", Git: "#f5c2e7",
			Muted: "#9399b2", Accent: "#89dceb", Separator: "#45475a", Number: "#cdd6f4",
		},
		"nord": {
			OK: "#a3be8c", Warn: "#ebcb8b", Critical: "#bf616a",
			Model: "#81a1c1", Project: "#8fbcbb", Git: "#b48ead",
			Muted: "#8891a6", Accent: "#88c0d0", Separator: "#4c566a", Number: "#eceff4",
		},
		"minimal-mono": {
			OK: "#9ece6a", Warn: "#e0af68", Critical: "#f7768e",
			Model: "#eceff4", Project: "#a9b1c3", Git: "#939bb0",
			Muted: "#6e7688", Accent: "#d4d8e2", Separator: "#3a3f4b", Number: "#e2e6f0",
		},
		"capsule": {
			OK: "#9ece6a", Warn: "#f2c16b", Critical: "#ff7a93",
			Model: "#9ab8ff", Project: "#73daca", Git: "#c9a8ff",
			Muted: "#7c87a6", Accent: "#7dcfff", Separator: "#3a4563", Number: "#eef2ff",
		},
	}

	for _, name := range wantOrder {
		preset, ok := config.ThemePreset(name)
		if !ok {
			t.Fatalf("ThemePreset(%q) not found", name)
		}
		if preset.Name != name {
			t.Errorf("ThemePreset(%q).Name = %q", name, preset.Name)
		}
		if preset.Icons != "unicode" || preset.Separator != "  " {
			t.Errorf("ThemePreset(%q) icons=%q sep=%q, want unicode / '  '", name, preset.Icons, preset.Separator)
		}
		if preset.Colors != wantPalettes[name] {
			t.Errorf("ThemePreset(%q).Colors = %+v, want %+v", name, preset.Colors, wantPalettes[name])
		}
		wantCapsule := name == "capsule"
		if preset.Capsule != wantCapsule {
			t.Errorf("ThemePreset(%q).Capsule = %v, want %v", name, preset.Capsule, wantCapsule)
		}
	}

	if _, ok := config.ThemePreset("unknown"); ok {
		t.Fatalf("ThemePreset(unknown) unexpectedly succeeded")
	}

	// Default PresetProfile("full") keeps zero theme name/separator/colors; EffectiveTheme fills R5 default with no explicit flags.
	full, err := config.PresetProfile("full")
	if err != nil {
		t.Fatalf("PresetProfile(full): %v", err)
	}
	if full.Theme.Name != "" || full.Theme.Separator != "" || full.Theme.Colors != (config.ColorPalette{}) {
		t.Fatalf("PresetProfile(full) must keep zero Theme Name/Separator/Colors, got %+v", full.Theme)
	}
	effDefault := full.EffectiveTheme()
	if effDefault.ExplicitName || effDefault.ExplicitColors.Any() {
		t.Fatalf("default EffectiveTheme should have ExplicitName=false and !ExplicitColors.Any(), got %+v", effDefault)
	}
	if effDefault.Colors != wantPalettes["default"] {
		t.Fatalf("default EffectiveTheme colors = %+v, want R5 default %+v", effDefault.Colors, wantPalettes["default"])
	}

	// Explicit theme.name="default" sets ExplicitName=true without touching ExplicitColors.
	explicitDef := full
	explicitDef.Theme.Name = "default"
	effExpDef := explicitDef.EffectiveTheme()
	if !effExpDef.ExplicitName || effExpDef.ExplicitColors.Any() {
		t.Fatalf("explicit theme.name=default got ExplicitName=%v ExplicitColors.Any=%v", effExpDef.ExplicitName, effExpDef.ExplicitColors.Any())
	}

	// Explicit same-hex color override sets only that single slot in ColorOverrideMask.
	sameHex := full
	sameHex.Theme.Colors.Model = "#7aa2f7"
	effSameHex := sameHex.EffectiveTheme()
	if effSameHex.ExplicitName {
		t.Fatalf("same-hex color override must not set ExplicitName")
	}
	if !effSameHex.ExplicitColors.Any() || !effSameHex.ExplicitColors.Has("model") {
		t.Fatalf("expected ExplicitColors.Has(model)==true, got %+v", effSameHex.ExplicitColors)
	}
	for _, slot := range []string{"ok", "warn", "critical", "project", "git", "muted", "accent", "separator", "number"} {
		if effSameHex.ExplicitColors.Has(slot) {
			t.Errorf("unexpected ExplicitColors.Has(%q)==true", slot)
		}
	}

	// Value-type comparability of ColorOverrideMask.
	var m1, m2 config.ColorOverrideMask
	m1.Set("model")
	m2.Set("model")
	if m1 != m2 {
		t.Fatalf("ColorOverrideMask value equality failed")
	}
}

func TestResolveForHostSingleEntryAndCLIOverridePrecedence(t *testing.T) {
	base, err := config.PresetProfile("full")
	if err != nil {
		t.Fatalf("PresetProfile(full): %v", err)
	}
	global := config.Profile{
		Theme: config.ThemeSpec{
			Colors: config.ColorPalette{Model: "#FF5500"},
		},
		HostOverrides: map[string]*config.Profile{
			"codex": {
				Theme: config.ThemeSpec{Name: "capsule"},
			},
			"pi": {
				Layout: config.LayoutSpec{PaddingTop: pInt(1)},
			},
		},
	}
	eff := config.ApplyGlobalProfile(base, global)

	// Single-entry resolution for codex clears HostOverrides.
	codexProf := config.ResolveForHost(eff, "codex")
	if codexProf.HostOverrides != nil {
		t.Fatalf("ResolveForHost must clear HostOverrides, got %+v", codexProf.HostOverrides)
	}
	if codexProf.Theme.Name != "capsule" || !codexProf.EffectiveTheme().Capsule {
		t.Fatalf("codex resolved theme = %+v, want capsule", codexProf.EffectiveTheme())
	}

	// Overlay CLI --theme nord after ResolveForHost; second ResolveForHost is idempotent and preserves CLI override + global color.
	codexProf.Theme.Name = "nord"
	codexAgain := config.ResolveForHost(codexProf, "codex")
	if codexAgain.HostOverrides != nil {
		t.Fatalf("second ResolveForHost must keep HostOverrides nil")
	}
	th := codexAgain.EffectiveTheme()
	if th.Name != "nord" || th.Capsule {
		t.Fatalf("CLI override lost: got Name=%q Capsule=%v", th.Name, th.Capsule)
	}
	if th.Colors.Model != "#FF5500" {
		t.Fatalf("global model override lost: got %q, want #FF5500", th.Colors.Model)
	}
	if !th.ExplicitName || !th.ExplicitColors.Has("model") || th.ExplicitColors.Has("accent") {
		t.Fatalf("unexpected explicit flags: ExplicitName=%v mask=%+v", th.ExplicitName, th.ExplicitColors)
	}
	if th.Colors.Accent != "#88c0d0" {
		t.Fatalf("expected nord accent #88c0d0, got %q", th.Colors.Accent)
	}

	// Pi host override records PiPaddingTopExplicit=true; without pi host override it stays false.
	piProf := config.ResolveForHost(eff, "pi")
	if !piProf.PiPaddingTopExplicit {
		t.Fatalf("expected PiPaddingTopExplicit=true when hostOverrides.pi.layout.paddingTop is set")
	}
	if piProf.HostOverrides != nil {
		t.Fatalf("expected HostOverrides nil after ResolveForHost(pi)")
	}
	if !config.ResolveForHost(piProf, "pi").PiPaddingTopExplicit {
		t.Fatalf("expected second ResolveForHost(pi) to preserve PiPaddingTopExplicit=true")
	}

	globalTopOnly := config.ApplyGlobalProfile(base, config.Profile{
		Layout: config.LayoutSpec{PaddingTop: pInt(1)},
	})
	if config.ResolveForHost(globalTopOnly, "pi").PiPaddingTopExplicit {
		t.Fatalf("expected PiPaddingTopExplicit=false when paddingTop is only set globally")
	}
}

func TestLayoutAndPathValidationMergeDiffZeroPreservation(t *testing.T) {
	// 1. Global horizontalPadding=4 + workspace paddingLeft=0 => padL=0, padR=4.
	base, err := config.PresetProfile("full")
	if err != nil {
		t.Fatalf("PresetProfile(full): %v", err)
	}
	global := config.ApplyGlobalProfile(base, config.Profile{
		Theme:  config.ThemeSpec{Name: "nord"},
		Layout: config.LayoutSpec{HorizontalPadding: 4},
	})
	ws := config.Profile{
		Layout: config.LayoutSpec{PaddingLeft: pInt(0)},
	}
	merged, warns := config.MergeWorkspaceOverlay(global, ws, false)
	if len(warns) != 0 {
		t.Fatalf("unexpected warnings: %+v", warns)
	}
	if merged.Layout.PaddingLeft == nil || *merged.Layout.PaddingLeft != 0 {
		t.Fatalf("expected non-nil PaddingLeft=0, got %v", merged.Layout.PaddingLeft)
	}
	if merged.EffectivePaddingLeft() != 0 || merged.EffectivePaddingRight() != 4 {
		t.Fatalf("EffectivePadding = (%d, %d), want (0, 4)", merged.EffectivePaddingLeft(), merged.EffectivePaddingRight())
	}
	if merged.Theme.Name != "nord" {
		t.Fatalf("expected merged theme.name=nord, got %q", merged.Theme.Name)
	}

	// 2. DiffProfile emits Set for explicit 0 and preserves hostOverrides with only explicit 0; CloneProfile isolates pointers.
	draft := config.Profile{
		Layout: config.LayoutSpec{
			PaddingLeft: pInt(0),
			PaddingTop:  pInt(0),
			RowGap:      pInt(0),
		},
		HostOverrides: map[string]*config.Profile{
			"pi": {
				Layout: config.LayoutSpec{PaddingTop: pInt(0)},
			},
		},
	}
	ops := config.DiffProfile(config.Profile{}, draft)
	wantOps := map[string]any{
		"/layout/paddingLeft":                 0,
		"/layout/paddingTop":                  0,
		"/layout/rowGap":                      0,
		"/hostOverrides/pi/layout/paddingTop": 0,
	}
	for ptr, wantVal := range wantOps {
		found := false
		for _, op := range ops {
			if op.Pointer == ptr && !op.Remove && op.Value == wantVal {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("DiffProfile missing Set %s=%v in %+v", ptr, wantVal, ops)
		}
	}

	// json:"-" fields must not trick isEmptyProfile into keeping an empty hostOverride.
	emptyWithHiddenFlags := config.Profile{
		HostOverrides: map[string]*config.Profile{
			"codex": {
				PiPaddingTopExplicit: true,
				Theme:                config.ThemeSpec{ExplicitName: true, Capsule: true},
			},
		},
	}
	baseWithHost := config.Profile{
		HostOverrides: map[string]*config.Profile{
			"codex": {Theme: config.ThemeSpec{Name: "nord"}},
		},
	}
	removeOps := config.DiffProfile(baseWithHost, emptyWithHiddenFlags)
	if len(removeOps) != 1 || !removeOps[0].Remove || removeOps[0].Pointer != "/hostOverrides/codex" {
		t.Fatalf("expected Remove /hostOverrides/codex ignoring json:'-' flags, got %+v", removeOps)
	}

	// CloneProfile deep copy check for all new *int pointers.
	orig := config.Profile{
		Layout: config.LayoutSpec{
			PaddingLeft:  pInt(2),
			PaddingRight: pInt(3),
			PaddingTop:   pInt(1),
			RowGap:       pInt(1),
			MinGap:       pInt(4),
			Path: config.PathSpec{
				Style:     "tail",
				Depth:     pInt(3),
				MaxLength: pInt(24),
			},
		},
	}
	cloned := config.CloneProfile(orig)
	*cloned.Layout.PaddingLeft = 9
	*cloned.Layout.PaddingRight = 9
	*cloned.Layout.PaddingTop = 4
	*cloned.Layout.RowGap = 2
	*cloned.Layout.MinGap = 8
	*cloned.Layout.Path.Depth = 5
	*cloned.Layout.Path.MaxLength = 40
	if *orig.Layout.PaddingLeft != 2 || *orig.Layout.PaddingRight != 3 || *orig.Layout.PaddingTop != 1 ||
		*orig.Layout.RowGap != 1 || *orig.Layout.MinGap != 4 || *orig.Layout.Path.Depth != 3 || *orig.Layout.Path.MaxLength != 24 {
		t.Fatalf("CloneProfile failed to deep-copy layout/path pointers: orig=%+v", orig.Layout)
	}

	// 3. Invalid values rejected by ValidateProfile.
	invalidProfiles := []struct {
		name string
		prof config.Profile
	}{
		{"path.depth=0", config.Profile{Layout: config.LayoutSpec{Path: config.PathSpec{Depth: pInt(0)}}}},
		{"path.depth=11", config.Profile{Layout: config.LayoutSpec{Path: config.PathSpec{Depth: pInt(11)}}}},
		{"path.maxLength=7", config.Profile{Layout: config.LayoutSpec{Path: config.PathSpec{MaxLength: pInt(7)}}}},
		{"path.maxLength=121", config.Profile{Layout: config.LayoutSpec{Path: config.PathSpec{MaxLength: pInt(121)}}}},
		{"path.style=invalid", config.Profile{Layout: config.LayoutSpec{Path: config.PathSpec{Style: "invalid"}}}},
		{"paddingLeft=-1", config.Profile{Layout: config.LayoutSpec{PaddingLeft: pInt(-1)}}},
		{"paddingLeft=21", config.Profile{Layout: config.LayoutSpec{PaddingLeft: pInt(21)}}},
		{"paddingRight=21", config.Profile{Layout: config.LayoutSpec{PaddingRight: pInt(21)}}},
		{"paddingTop=5", config.Profile{Layout: config.LayoutSpec{PaddingTop: pInt(5)}}},
		{"rowGap=3", config.Profile{Layout: config.LayoutSpec{RowGap: pInt(3)}}},
		{"minGap=0", config.Profile{Layout: config.LayoutSpec{MinGap: pInt(0)}}},
		{"minGap=17", config.Profile{Layout: config.LayoutSpec{MinGap: pInt(17)}}},
		{"alignMode=center", config.Profile{Layout: config.LayoutSpec{AlignMode: "center"}}},
		{"theme.name=unknown", config.Profile{Theme: config.ThemeSpec{Name: "unknown"}}},
	}
	for _, tc := range invalidProfiles {
		if err := config.ValidateProfile(tc.prof, false); err == nil {
			t.Errorf("ValidateProfile(%s) succeeded, want error", tc.name)
		}
	}

	// 4. ValidateAndCoerceSet and ValidateUnsetPath cover all new keys (including hostOverrides).
	validSets := []struct {
		key  string
		raw  string
		ptr  string
		want any
	}{
		{"layout.paddingLeft", "0", "/layout/paddingLeft", 0},
		{"layout.paddingRight", "20", "/layout/paddingRight", 20},
		{"layout.paddingTop", "4", "/layout/paddingTop", 4},
		{"layout.rowGap", "2", "/layout/rowGap", 2},
		{"layout.alignMode", "flow", "/layout/alignMode", "flow"},
		{"layout.minGap", "1", "/layout/minGap", 1},
		{"layout.path.style", "full", "/layout/path/style", "full"},
		{"layout.path.depth", "10", "/layout/path/depth", 10},
		{"layout.path.maxLength", "8", "/layout/path/maxLength", 8},
		{"theme.name", "tokyo-night", "/theme/name", "tokyo-night"},
		{"hostOverrides.codex.theme.name", "capsule", "/hostOverrides/codex/theme/name", "capsule"},
		{"hostOverrides.pi.layout.paddingTop", "0", "/hostOverrides/pi/layout/paddingTop", 0},
		{"metrics.default.barStyle", "squares", "/metrics/default/barStyle", "squares"},
	}
	for _, tc := range validSets {
		ptr, val, err := config.ValidateAndCoerceSet(tc.key, tc.raw, false)
		if err != nil {
			t.Errorf("ValidateAndCoerceSet(%q, %q) error: %v", tc.key, tc.raw, err)
			continue
		}
		if ptr != tc.ptr || !reflect.DeepEqual(val, tc.want) {
			t.Errorf("ValidateAndCoerceSet(%q, %q) = (%q, %#v), want (%q, %#v)", tc.key, tc.raw, ptr, val, tc.ptr, tc.want)
		}
		if _, err := config.ValidateUnsetPath(tc.key, false); err != nil {
			t.Errorf("ValidateUnsetPath(%q) error: %v", tc.key, err)
		}
	}

	invalidSets := [][2]string{
		{"layout.paddingLeft", "21"},
		{"layout.paddingTop", "5"},
		{"layout.rowGap", "3"},
		{"layout.minGap", "0"},
		{"layout.alignMode", "center"},
		{"layout.path.style", "short"},
		{"layout.path.depth", "0"},
		{"layout.path.maxLength", "7"},
		{"theme.name", "unknown"},
	}
	for _, tc := range invalidSets {
		if _, _, err := config.ValidateAndCoerceSet(tc[0], tc[1], false); err == nil {
			t.Errorf("ValidateAndCoerceSet(%q, %q) succeeded, want error", tc[0], tc[1])
		}
	}

	// 5. PresetProfile("full") matches Material 3 four-row balanced wide/narrow anchors & narrow hideSegments.
	wantRows := []config.RowSpec{
		{Left: []string{"status", "model", "project", "git"}, Right: []string{"duration", "cost"}},
		{Left: []string{"context", "cache", "tokens"}, Right: []string{"quota:primary"}},
		{Left: []string{"tools", "agents", "tasks"}, Right: []string{"quota:secondary"}},
		{Left: []string{"mcp", "environment"}, Right: []string{"sandbox", "speed"}},
	}
	if !reflect.DeepEqual(base.Layout.Rows, wantRows) {
		t.Fatalf("PresetProfile(full).Layout.Rows = %+v, want %+v", base.Layout.Rows, wantRows)
	}
	wantNarrowRows := []config.RowSpec{
		{Left: []string{"status", "model"}, Right: []string{"duration", "cost"}},
		{Left: []string{"project", "git"}, Right: []string{"context"}},
		{Left: []string{"cache", "tokens"}, Right: []string{"quota:primary"}},
		{Left: []string{"tools", "agents", "tasks"}, Right: []string{"quota:secondary"}},
		{Left: []string{"mcp", "environment"}, Right: []string{"sandbox", "speed"}},
	}
	if !reflect.DeepEqual(base.Layout.Narrow.Rows, wantNarrowRows) {
		t.Fatalf("PresetProfile(full).Layout.Narrow.Rows = %+v, want %+v", base.Layout.Narrow.Rows, wantNarrowRows)
	}
	wantHide := []string{"environment", "session"}
	if !reflect.DeepEqual(base.Layout.Narrow.HideSegments, wantHide) {
		t.Fatalf("PresetProfile(full).Layout.Narrow.HideSegments = %v, want %v", base.Layout.Narrow.HideSegments, wantHide)
	}
}

func TestDefaultPaddingTopZeroAndSchemaDefault(t *testing.T) {
	if config.DefaultPaddingTop != 0 {
		t.Errorf("config.DefaultPaddingTop = %d, want 0", config.DefaultPaddingTop)
	}
	if got := (config.Profile{}).EffectivePaddingTop(); got != 0 {
		t.Errorf("Profile{}.EffectivePaddingTop() = %d, want 0", got)
	}

	var doc map[string]any
	if err := json.Unmarshal(schemas.ConfigSchemaJSON, &doc); err != nil {
		t.Fatalf("unmarshal schemas.ConfigSchemaJSON: %v", err)
	}
	defs, ok := doc["$defs"].(map[string]any)
	if !ok {
		t.Fatalf("schema missing $defs object")
	}
	layoutSpec, ok := defs["layoutSpec"].(map[string]any)
	if !ok {
		t.Fatalf("schema missing $defs.layoutSpec object")
	}
	props, ok := layoutSpec["properties"].(map[string]any)
	if !ok {
		t.Fatalf("schema missing $defs.layoutSpec.properties object")
	}
	padTop, ok := props["paddingTop"].(map[string]any)
	if !ok {
		t.Fatalf("schema missing $defs.layoutSpec.properties.paddingTop object")
	}
	defVal, exists := padTop["default"]
	if !exists {
		t.Fatalf("schema $defs.layoutSpec.properties.paddingTop missing default")
	}
	num, ok := defVal.(float64)
	if !ok || num != 0 {
		t.Errorf("schema $defs.layoutSpec.properties.paddingTop.default = %#v, want 0", defVal)
	}
}
