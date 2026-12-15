package app_test

import (
	"strings"
	"testing"

	"github.com/FlameMida/agent-hud/internal/app"
	"github.com/FlameMida/agent-hud/internal/domain/config"
	"github.com/FlameMida/agent-hud/internal/domain/layout"
	"github.com/FlameMida/agent-hud/internal/port"
)

func TestPlan4ReviewRedactControlCharGlueMapKeysAndLocale(t *testing.T) {
	masked := layout.MaskSecretsPreserveWhitespace("Bearer\tsupersecret12345 --token\tanothersecret678")
	if strings.Contains(masked, "supersecret12345") || strings.Contains(masked, "anothersecret678") {
		t.Fatalf("MaskSecretsPreserveWhitespace leaked secret after tab glue: %q", masked)
	}

	prof := config.Profile{
		Locale:    "Bearer sk-locale999999",
		HUDLocale: "sk-hudloc888888",
		Layout: config.LayoutSpec{
			Rows: []config.RowSpec{{Left: []string{"sk-rowseg777777"}}},
		},
		Pricing: config.PricingSpec{
			Overrides:          map[string]config.PricingOverrideSpec{"sk-pricekey666666": {}},
			ChannelMultipliers: map[string]float64{"sk-chankey555555": 1.5},
		},
		HostOverrides: map[string]*config.Profile{
			"sk-hostkey444444": {},
		},
	}
	rp := app.RedactProfileForOutput(prof)
	if strings.Contains(rp.Locale, "sk-locale999999") || strings.Contains(rp.HUDLocale, "sk-hudloc888888") {
		t.Fatalf("locale leaked: %+v", rp)
	}
	if strings.Contains(rp.Layout.Rows[0].Left[0], "sk-rowseg777777") {
		t.Fatalf("layout row leaked: %+v", rp.Layout.Rows)
	}
	for k := range rp.Pricing.Overrides {
		if strings.Contains(k, "sk-pricekey666666") {
			t.Fatalf("pricing override key leaked: %q", k)
		}
	}
	for k := range rp.Pricing.ChannelMultipliers {
		if strings.Contains(k, "sk-chankey555555") {
			t.Fatalf("channel multiplier key leaked: %q", k)
		}
	}
	for k := range rp.HostOverrides {
		if strings.Contains(k, "sk-hostkey444444") {
			t.Fatalf("hostOverride key leaked: %q", k)
		}
	}

	rm := app.RedactRawMapForOutput(map[string]any{"sk-rawkey333333": "ok"})
	for k := range rm {
		if strings.Contains(k, "sk-rawkey333333") {
			t.Fatalf("raw map key leaked: %q", k)
		}
	}

	det := app.RedactInitDetectReport(port.InitDetectReport{
		Config: port.InitConfigStatus{EffectiveLocale: "sk-detloc222222"},
	})
	if strings.Contains(det.Config.EffectiveLocale, "sk-detloc222222") {
		t.Fatalf("InitDetectReport.Config.EffectiveLocale leaked: %q", det.Config.EffectiveLocale)
	}
}
