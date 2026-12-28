package layout_test

import (
	"strings"
	"testing"

	"github.com/FlameMida/agent-hud/internal/domain/config"
	"github.com/FlameMida/agent-hud/internal/domain/hud"
	"github.com/FlameMida/agent-hud/internal/domain/layout"
)

func TestSanitizeExternalModelIdentifier_BlocksSchemelessUserInfoAndEmailInURL(t *testing.T) {
	t.Run("schemeless_userinfo_and_non_version_at_suffix_blocked", func(t *testing.T) {
		cases := []struct {
			raw    string
			forbid []string
		}{
			{
				raw:    "alice:SecretPass99@10.0.0.8",
				forbid: []string{"alice", "SecretPass99", "10.0.0.8"},
			},
			{
				raw:    "openrouter/alice:SecretPass99@10.0.0.8:8443",
				forbid: []string{"alice", "SecretPass99", "10.0.0.8", "8443"},
			},
			{
				raw:    "alice:Secret!@localhost",
				forbid: []string{"alice", "Secret!", "localhost"},
			},
			{
				raw:    "alice@internal-proxy",
				forbid: []string{"alice", "internal-proxy"},
			},
		}
		for _, tc := range cases {
			got := layout.SanitizeExternalModelIdentifier(tc.raw, "model")
			if !strings.HasPrefix(got, "redacted-model-") {
				t.Errorf("SanitizeExternalModelIdentifier(%q) = %q, want redacted-model-* prefix", tc.raw, got)
			}
			for _, bad := range tc.forbid {
				if strings.Contains(got, bad) {
					t.Errorf("SanitizeExternalModelIdentifier(%q) = %q leaked %q", tc.raw, got, bad)
				}
			}
		}
	})

	t.Run("legitimate_version_date_at_suffix_still_preserved", func(t *testing.T) {
		gotDate := layout.SanitizeExternalModelIdentifier("claude-sonnet-4@20250514", "model")
		if !strings.HasSuffix(gotDate, "/claude-sonnet-4") {
			t.Errorf("got %q, want suffix /claude-sonnet-4", gotDate)
		}
		gotVer := layout.SanitizeExternalModelIdentifier("openrouter/gemini-2.5-pro@v1.2", "model")
		if !strings.HasSuffix(gotVer, "/gemini-2.5-pro") {
			t.Errorf("got %q, want suffix /gemini-2.5-pro", gotVer)
		}
	})

	t.Run("email_username_in_url_authority_masks_full_userinfo", func(t *testing.T) {
		inputs := []string{
			"https://alice@corp.com:SecretPass99@10.0.0.8:8443/v1/claude-sonnet-4",
			"//alice@corp.com:SecretPass99@localhost/v1/claude-sonnet-4",
		}
		for _, in := range inputs {
			for fnName, got := range map[string]string{
				"RedactText":                 layout.RedactText(in),
				"RedactSensitive":            layout.RedactSensitive(in),
				"MaskSecretsPreserveWS":      layout.MaskSecretsPreserveWhitespace(in),
				"SanitizeExternalModelIdent": layout.SanitizeExternalModelIdentifier(in, "model"),
			} {
				for _, secret := range []string{"SecretPass99", "alice@corp.com", "corp.com"} {
					if strings.Contains(got, secret) {
						t.Errorf("%s(%q) = %q leaked %q", fnName, in, got, secret)
					}
				}
			}
		}
	})
}

func TestRenderModel_RedactsRouteTagAndRenderContextBoldsPercent(t *testing.T) {
	prof, _ := config.PresetProfile("full")
	st := hud.CanonicalState{
		HostID: "agy",
		Model: hud.ModelInfo{
			DisplayName: "Gemini 3 Pro",
			RouteTag:    "https://alice:SecretPass99@proxy.local/r",
		},
		Context: hud.MetricRatio{
			Used: 420_000, Limit: 1_000_000, HasLimit: true, UsedPct: 42, HasPct: true,
		},
	}
	b := layout.NewBuilder(nil)
	ir := b.Build(st, prof, 120)

	foundModel := false
	foundCtxPctBold := false
	for _, row := range ir.Rows {
		for _, seg := range append(append([]layout.SegmentNode(nil), row.Left...), row.Right...) {
			switch seg.ID {
			case "model":
				foundModel = true
				for _, sp := range seg.Spans {
					if strings.Contains(sp.Text, "SecretPass99") || strings.Contains(sp.Text, "alice") {
						t.Fatalf("renderModel leaked RouteTag credentials: %q", sp.Text)
					}
				}
			case "context":
				for _, sp := range seg.Spans {
					if sp.Kind == layout.SpanText && strings.TrimSpace(sp.Text) == "42%" && sp.Bold {
						foundCtxPctBold = true
					}
					if sp.Kind == layout.SpanText && strings.Contains(sp.Text, "420k/1M") && sp.Bold {
						t.Fatalf("context fraction ExtraText must remain non-bold muted: %+v", sp)
					}
				}
			}
		}
	}
	if !foundModel {
		t.Fatal("expected model segment in built LayoutIR")
	}
	if !foundCtxPctBold {
		t.Fatal("expected context percentage span '42%' to have Bold=true matching quota and final-hud-v8")
	}
}
