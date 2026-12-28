package app_test

import (
	"testing"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/jsonc"
	"github.com/FlameMida/agent-hud/internal/app"
)

func TestConfigServiceGetExactIntAndRFC6901Path(t *testing.T) {
	cfgDir := t.TempDir()
	store := jsonc.NewStore(cfgDir)
	svc := app.NewConfigService(store)

	if err := svc.Set("", false, []string{"/pricing/overrides/openai~1gpt-5.4/contextWindow=100000000"}); err != nil {
		t.Fatalf("Set RFC 6901 path failed: %v", err)
	}

	gotPtr, err := svc.Get("", "/pricing/overrides/openai~1gpt-5.4/contextWindow")
	if err != nil {
		t.Fatalf("Get RFC 6901 path failed: %v", err)
	}
	if gotPtr != "100000000" {
		t.Fatalf("Get RFC 6901 contextWindow = %q, want exact integer \"100000000\"", gotPtr)
	}

	if err := svc.Set("", false, []string{"pricing.overrides.gpt-5.4.contextWindow=100000000"}); err != nil {
		t.Fatalf("Set dot path failed: %v", err)
	}
	gotDot, err := svc.Get("", "pricing.overrides.gpt-5.4.contextWindow")
	if err != nil {
		t.Fatalf("Get dot path failed: %v", err)
	}
	if gotDot != "100000000" {
		t.Fatalf("Get dot path contextWindow = %q, want exact integer \"100000000\"", gotDot)
	}
}

func TestConfigServiceGetDefaultThemeAndLayoutWithoutPollutingExplicitMask(t *testing.T) {
	cfgDir := t.TempDir()
	store := jsonc.NewStore(cfgDir)
	svc := app.NewConfigService(store)

	modelColor, err := svc.Get("", "theme.colors.model")
	if err != nil {
		t.Fatalf("Get(theme.colors.model) on empty config failed: %v", err)
	}
	if modelColor != "#7aa2f7" {
		t.Fatalf("Get(theme.colors.model) = %q, want #7aa2f7", modelColor)
	}

	padLeft, err := svc.Get("", "layout.paddingLeft")
	if err != nil {
		t.Fatalf("Get(layout.paddingLeft) on empty config failed: %v", err)
	}
	if padLeft != "2" {
		t.Fatalf("Get(layout.paddingLeft) = %q, want \"2\"", padLeft)
	}

	pathStyle, err := svc.Get("", "layout.path.style")
	if err != nil {
		t.Fatalf("Get(layout.path.style) failed: %v", err)
	}
	if pathStyle != "full" {
		t.Fatalf("Get(layout.path.style) = %q, want \"full\"", pathStyle)
	}

	costEnabled, err := svc.Get("", "cost.enabled")
	if err != nil {
		t.Fatalf("Get(cost.enabled) failed: %v", err)
	}
	if costEnabled != "false" {
		t.Fatalf("Get(cost.enabled) = %q, want \"false\"", costEnabled)
	}

	// Verify underlying LoadEffective profile is NOT polluted with explicit override flags.
	prof, _, err := store.LoadEffective("", "")
	if err != nil {
		t.Fatalf("LoadEffective: %v", err)
	}
	effTheme := prof.EffectiveTheme()
	if effTheme.ExplicitName || effTheme.ExplicitColors.Any() {
		t.Fatalf("ConfigService.Get polluted LoadEffective explicit mask: ExplicitName=%v mask=%+v", effTheme.ExplicitName, effTheme.ExplicitColors)
	}
}
