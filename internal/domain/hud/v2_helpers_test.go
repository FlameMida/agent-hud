package hud_test

import (
	"testing"

	"github.com/FlameMida/agent-hud/internal/domain/hud"
)

func TestDefaultContextWindowStripsGatewayPrefixes(t *testing.T) {
	cases := []struct {
		modelID string
		want    int64
	}{
		{modelID: "magpie/google/models/gemini-4-neon", want: 1_000_000},
		{modelID: "MODEL_GOOGLE_GEMINI_INTERNAL_BYOM", want: 1_000_000},
		{modelID: "claude-opus-4-6[1m]", want: 1_000_000},
		{modelID: "openrouter/anthropic/claude-sonnet-4-5", want: 200_000},
		{modelID: "claude-sonnet-4-5", want: 200_000},
		{modelID: "gpt-6.3-astra", want: 1_000_000},
		{modelID: "openai/gpt-5.4", want: 400_000},
		{modelID: "gpt-5.4", want: 400_000},
		{modelID: "glm-5.4", want: 200_000},
		{modelID: "deepseek-r1", want: 128_000},
		{modelID: "totally-unknown-custom-model-v99", want: 0},
		{modelID: "", want: 0},
	}

	for _, tc := range cases {
		if got := hud.DefaultContextWindow(tc.modelID); got != tc.want {
			t.Errorf("DefaultContextWindow(%q) = %d, want %d", tc.modelID, got, tc.want)
		}
	}
}

func TestResolveEffortTokenThreeState(t *testing.T) {
	cases := []struct {
		raw       string
		wantState hud.EffortState
		wantToken string
	}{
		{raw: "", wantState: hud.EffortUnset, wantToken: ""},
		{raw: "   ", wantState: hud.EffortUnset, wantToken: ""},
		{raw: "auto", wantState: hud.EffortUnset, wantToken: ""},
		{raw: "DEFAULT", wantState: hud.EffortUnset, wantToken: ""},
		{raw: "off", wantState: hud.EffortDisabled, wantToken: ""},
		{raw: "NONE", wantState: hud.EffortDisabled, wantToken: ""},
		{raw: "disabled", wantState: hud.EffortDisabled, wantToken: ""},
		{raw: "XHigh", wantState: hud.EffortSet, wantToken: "xhigh"},
		{raw: "medium", wantState: hud.EffortSet, wantToken: "medium"},
		{raw: "Max", wantState: hud.EffortSet, wantToken: "max"},
		{raw: "low", wantState: hud.EffortSet, wantToken: "low"},
		{raw: "minimal", wantState: hud.EffortSet, wantToken: "minimal"},
	}

	for _, tc := range cases {
		gotState, gotToken := hud.ResolveEffortToken(tc.raw)
		if gotState != tc.wantState || gotToken != tc.wantToken {
			t.Errorf("ResolveEffortToken(%q) = (%v, %q), want (%v, %q)",
				tc.raw, gotState, gotToken, tc.wantState, tc.wantToken)
		}
	}
}

func TestQuotaScopeKeyPreservesProviderSharingAndIsolatesAgyAccounts(t *testing.T) {
	cases := []struct {
		name        string
		hostID      string
		provider    string
		modelID     string
		billingMode string
		emailHash   string
		want        string
	}{
		{
			name:   "claude official anthropic",
			hostID: "claude", modelID: "claude-opus-4-6",
			want: "provider-anthropic",
		},
		{
			name:   "pi official anthropic",
			hostID: "pi", provider: "anthropic", modelID: "claude-sonnet-4-5",
			want: "provider-anthropic",
		},
		{
			name:   "codex official openai",
			hostID: "codex", modelID: "gpt-5.4",
			want: "provider-openai",
		},
		{
			name:   "pi official openai",
			hostID: "pi", provider: "openai", modelID: "gpt-5.4",
			want: "provider-openai",
		},
		{
			name:   "pi third party gateway isolated",
			hostID: "pi", provider: "openrouter", modelID: "anthropic/claude-sonnet-4-5",
			want: "",
		},
		{
			name:        "agy subscription with email hash",
			hostID:      "agy",
			billingMode: "subscription",
			emailHash:   "a1b2c3d4e5f67890abcdef",
			want:        "agy-a1b2c3d4e5f6",
		},
		{
			name:        "agy subscription without email",
			hostID:      "agy",
			billingMode: "subscription",
			want:        "agy",
		},
		{
			name:        "agy unknown billing mode",
			hostID:      "agy",
			billingMode: "",
			want:        "",
		},
		{
			name:        "claude explicit api billing mode",
			hostID:      "claude",
			modelID:     "claude-opus-4-6",
			billingMode: "api",
			want:        "",
		},
		{
			name:        "agy api billing mode with email hash",
			hostID:      "agy",
			billingMode: "api",
			emailHash:   "a1b2c3d4e5f67890",
			want:        "",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := hud.QuotaScopeKey(tc.hostID, tc.provider, tc.modelID, tc.billingMode, tc.emailHash)
			if got != tc.want {
				t.Errorf("QuotaScopeKey(%q,%q,%q,%q,%q) = %q, want %q",
					tc.hostID, tc.provider, tc.modelID, tc.billingMode, tc.emailHash, got, tc.want)
			}
		})
	}
}
