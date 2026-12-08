package hud_test

import (
	"testing"

	"github.com/FlameMida/agent-hud/internal/domain/hud"
)

func TestCanonicalProviderMapping(t *testing.T) {
	tests := []struct {
		name             string
		hostID           string
		explicitProvider string
		modelID          string
		want             string
	}{
		{
			name:   "agy always stays host-scoped empty provider",
			hostID: "agy", explicitProvider: "anthropic", modelID: "claude-sonnet-4",
			want: "",
		},
		{
			name:   "claude always maps to anthropic",
			hostID: "claude", explicitProvider: "", modelID: "claude-opus-4-6",
			want: "anthropic",
		},
		{
			name:   "pi explicit anthropic",
			hostID: "pi", explicitProvider: "Anthropic", modelID: "claude-sonnet-4-5",
			want: "anthropic",
		},
		{
			name:   "pi explicit openai",
			hostID: "pi", explicitProvider: "openai", modelID: "gpt-5",
			want: "openai",
		},
		{
			name:   "pi explicit openai-codex stays distinct from openai api",
			hostID: "pi", explicitProvider: "openai-codex", modelID: "gpt-5.4",
			want: "openai-codex",
		},
		{
			name:   "pi openrouter gateway never collapses into anthropic even for claude model",
			hostID: "pi", explicitProvider: "openrouter", modelID: "anthropic/claude-sonnet-4",
			want: "openrouter",
		},
		{
			name:   "pi bedrock gateway stays amazon-bedrock",
			hostID: "pi", explicitProvider: "amazon-bedrock", modelID: "claude-3-7-sonnet",
			want: "amazon-bedrock",
		},
		{
			name:   "pi empty explicit provider falls back to anthropic for claude model id",
			hostID: "pi", explicitProvider: "", modelID: "claude-sonnet-4-5",
			want: "anthropic",
		},
		{
			name:   "pi empty explicit provider and unknown model returns empty",
			hostID: "pi", explicitProvider: "", modelID: "local-llama",
			want: "",
		},
		{
			name:   "codex explicit openai maps to openai",
			hostID: "codex", explicitProvider: "openai", modelID: "gpt-5.4",
			want: "openai",
		},
		{
			name:   "codex empty explicit provider defaults to openai",
			hostID: "codex", explicitProvider: "", modelID: "gpt-5.4",
			want: "openai",
		},
		{
			name:   "codex custom openrouter gateway stays isolated",
			hostID: "codex", explicitProvider: "openrouter", modelID: "openai/gpt-5",
			want: "openrouter",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := hud.CanonicalProvider(tc.hostID, tc.explicitProvider, tc.modelID)
			if got != tc.want {
				t.Fatalf("CanonicalProvider(%q, %q, %q) = %q, want %q",
					tc.hostID, tc.explicitProvider, tc.modelID, got, tc.want)
			}
		})
	}
}
