package pricing

// BuiltinCatalog returns the pure Go static fallback pricing and context-window table.
// Zero IO, zero network, zero func init().
func BuiltinCatalog() Catalog {
	return Catalog{
		SchemaVersion: 1,
		Source:        "builtin",
		Models: map[string]ModelPrice{
			// Anthropic Claude family
			"claude-opus-4-6": {
				InputPer1M: 15.0, OutputPer1M: 75.0, CacheReadPer1M: 1.5, CacheWrite5mPer1M: 18.75, CacheWrite1hPer1M: 30.0,
				LongContextThreshold: 200_000, LongContextInputPer1M: 30.0, LongContextOutputPer1M: 112.5,
				LongContextCacheReadPer1M: 3.0, LongContextCacheWrite5mPer1M: 37.5, LongContextCacheWrite1hPer1M: 60.0,
				ContextWindow: 200_000, MaxOutputTokens: 32_000,
			},
			"claude-sonnet-4-6": {
				InputPer1M: 3.0, OutputPer1M: 15.0, CacheReadPer1M: 0.3, CacheWrite5mPer1M: 3.75, CacheWrite1hPer1M: 6.0,
				LongContextThreshold: 200_000, LongContextInputPer1M: 6.0, LongContextOutputPer1M: 22.5,
				LongContextCacheReadPer1M: 0.6, LongContextCacheWrite5mPer1M: 7.5, LongContextCacheWrite1hPer1M: 12.0,
				ContextWindow: 200_000, MaxOutputTokens: 64_000,
			},
			"claude-opus-4-5": {
				InputPer1M: 15.0, OutputPer1M: 75.0, CacheReadPer1M: 1.5, CacheWrite5mPer1M: 18.75, CacheWrite1hPer1M: 30.0,
				LongContextThreshold: 200_000, LongContextInputPer1M: 30.0, LongContextOutputPer1M: 112.5,
				LongContextCacheReadPer1M: 3.0, LongContextCacheWrite5mPer1M: 37.5, LongContextCacheWrite1hPer1M: 60.0,
				ContextWindow: 200_000, MaxOutputTokens: 32_000,
			},
			"claude-sonnet-4-5": {
				InputPer1M: 3.0, OutputPer1M: 15.0, CacheReadPer1M: 0.3, CacheWrite5mPer1M: 3.75, CacheWrite1hPer1M: 6.0,
				LongContextThreshold: 200_000, LongContextInputPer1M: 6.0, LongContextOutputPer1M: 22.5,
				LongContextCacheReadPer1M: 0.6, LongContextCacheWrite5mPer1M: 7.5, LongContextCacheWrite1hPer1M: 12.0,
				ContextWindow: 200_000, MaxOutputTokens: 64_000,
			},
			"claude-haiku-4-5": {
				InputPer1M: 0.8, OutputPer1M: 4.0, CacheReadPer1M: 0.08, CacheWrite5mPer1M: 1.0, CacheWrite1hPer1M: 1.6,
				ContextWindow: 200_000, MaxOutputTokens: 8_192,
			},
			"claude-opus-4-1": {
				InputPer1M: 15.0, OutputPer1M: 75.0, CacheReadPer1M: 1.5, CacheWrite5mPer1M: 18.75, CacheWrite1hPer1M: 30.0,
				ContextWindow: 200_000, MaxOutputTokens: 32_000,
			},
			"claude-opus-4": {
				InputPer1M: 15.0, OutputPer1M: 75.0, CacheReadPer1M: 1.5, CacheWrite5mPer1M: 18.75, CacheWrite1hPer1M: 30.0,
				ContextWindow: 200_000, MaxOutputTokens: 32_000,
			},
			"claude-sonnet-4": {
				InputPer1M: 3.0, OutputPer1M: 15.0, CacheReadPer1M: 0.3, CacheWrite5mPer1M: 3.75, CacheWrite1hPer1M: 6.0,
				LongContextThreshold: 200_000, LongContextInputPer1M: 6.0, LongContextOutputPer1M: 22.5,
				LongContextCacheReadPer1M: 0.6, LongContextCacheWrite5mPer1M: 7.5, LongContextCacheWrite1hPer1M: 12.0,
				ContextWindow: 200_000, MaxOutputTokens: 64_000,
			},
			"claude-3-7-sonnet": {
				InputPer1M: 3.0, OutputPer1M: 15.0, CacheReadPer1M: 0.3, CacheWrite5mPer1M: 3.75, CacheWrite1hPer1M: 6.0,
				ContextWindow: 200_000, MaxOutputTokens: 64_000,
			},
			"claude-3-5-sonnet": {
				InputPer1M: 3.0, OutputPer1M: 15.0, CacheReadPer1M: 0.3, CacheWrite5mPer1M: 3.75, CacheWrite1hPer1M: 6.0,
				ContextWindow: 200_000, MaxOutputTokens: 8_192,
			},
			"claude-3-5-haiku": {
				InputPer1M: 0.8, OutputPer1M: 4.0, CacheReadPer1M: 0.08, CacheWrite5mPer1M: 1.0, CacheWrite1hPer1M: 1.6,
				ContextWindow: 200_000, MaxOutputTokens: 8_192,
			},

			// OpenAI GPT / o-series family
			"gpt-5.4": {
				InputPer1M: 2.5, OutputPer1M: 15.0, CacheReadPer1M: 0.25, CacheWrite5mPer1M: 2.5, CacheWrite1hPer1M: 2.5,
				ContextWindow: 400_000, MaxOutputTokens: 128_000,
			},
			"gpt-5.3-codex": {
				InputPer1M: 1.75, OutputPer1M: 14.0, CacheReadPer1M: 0.175, CacheWrite5mPer1M: 1.75, CacheWrite1hPer1M: 1.75,
				ContextWindow: 400_000, MaxOutputTokens: 128_000,
			},
			"gpt-5.2": {
				InputPer1M: 1.75, OutputPer1M: 14.0, CacheReadPer1M: 0.175, CacheWrite5mPer1M: 1.75, CacheWrite1hPer1M: 1.75,
				ContextWindow: 400_000, MaxOutputTokens: 128_000,
			},
			"gpt-5.1": {
				InputPer1M: 1.25, OutputPer1M: 10.0, CacheReadPer1M: 0.125, CacheWrite5mPer1M: 1.25, CacheWrite1hPer1M: 1.25,
				ContextWindow: 400_000, MaxOutputTokens: 128_000,
			},
			"gpt-5": {
				InputPer1M: 1.25, OutputPer1M: 10.0, CacheReadPer1M: 0.125, CacheWrite5mPer1M: 1.25, CacheWrite1hPer1M: 1.25,
				ContextWindow: 400_000, MaxOutputTokens: 128_000,
			},
			"gpt-5-mini": {
				InputPer1M: 0.25, OutputPer1M: 2.0, CacheReadPer1M: 0.025, CacheWrite5mPer1M: 0.25, CacheWrite1hPer1M: 0.25,
				ContextWindow: 400_000, MaxOutputTokens: 128_000,
			},
			"gpt-4.1": {
				InputPer1M: 2.0, OutputPer1M: 8.0, CacheReadPer1M: 0.5, CacheWrite5mPer1M: 2.0, CacheWrite1hPer1M: 2.0,
				ContextWindow: 1_000_000, MaxOutputTokens: 32_768,
			},
			"gpt-4.1-mini": {
				InputPer1M: 0.4, OutputPer1M: 1.6, CacheReadPer1M: 0.1, CacheWrite5mPer1M: 0.4, CacheWrite1hPer1M: 0.4,
				ContextWindow: 1_000_000, MaxOutputTokens: 32_768,
			},
			"gpt-4o": {
				InputPer1M: 2.5, OutputPer1M: 10.0, CacheReadPer1M: 1.25, CacheWrite5mPer1M: 2.5, CacheWrite1hPer1M: 2.5,
				ContextWindow: 128_000, MaxOutputTokens: 16_384,
			},
			"gpt-4o-mini": {
				InputPer1M: 0.15, OutputPer1M: 0.6, CacheReadPer1M: 0.075, CacheWrite5mPer1M: 0.15, CacheWrite1hPer1M: 0.15,
				ContextWindow: 128_000, MaxOutputTokens: 16_384,
			},
			"o3": {
				InputPer1M: 2.0, OutputPer1M: 8.0, CacheReadPer1M: 0.5, CacheWrite5mPer1M: 2.0, CacheWrite1hPer1M: 2.0,
				ContextWindow: 200_000, MaxOutputTokens: 100_000,
			},
			"o3-mini": {
				InputPer1M: 1.1, OutputPer1M: 4.4, CacheReadPer1M: 0.55, CacheWrite5mPer1M: 1.1, CacheWrite1hPer1M: 1.1,
				ContextWindow: 200_000, MaxOutputTokens: 100_000,
			},
			"o4-mini": {
				InputPer1M: 1.1, OutputPer1M: 4.4, CacheReadPer1M: 0.275, CacheWrite5mPer1M: 1.1, CacheWrite1hPer1M: 1.1,
				ContextWindow: 200_000, MaxOutputTokens: 100_000,
			},

			// Google Gemini family
			"gemini-2.5-pro": {
				InputPer1M: 1.25, OutputPer1M: 10.0, CacheReadPer1M: 0.3125, CacheWrite5mPer1M: 1.25, CacheWrite1hPer1M: 1.25,
				LongContextThreshold: 200_000, LongContextInputPer1M: 2.5, LongContextOutputPer1M: 15.0,
				LongContextCacheReadPer1M: 0.625, LongContextCacheWrite5mPer1M: 2.5, LongContextCacheWrite1hPer1M: 2.5,
				ContextWindow: 1_000_000, MaxOutputTokens: 65_536,
			},
			"gemini-2.5-flash": {
				InputPer1M: 0.3, OutputPer1M: 2.5, CacheReadPer1M: 0.075, CacheWrite5mPer1M: 0.3, CacheWrite1hPer1M: 0.3,
				ContextWindow: 1_000_000, MaxOutputTokens: 65_536,
			},
			"gemini-2.0-flash": {
				InputPer1M: 0.1, OutputPer1M: 0.4, CacheReadPer1M: 0.025, CacheWrite5mPer1M: 0.1, CacheWrite1hPer1M: 0.1,
				ContextWindow: 1_000_000, MaxOutputTokens: 8_192,
			},
			"gemini-3-pro": {
				InputPer1M: 2.0, OutputPer1M: 12.0, CacheReadPer1M: 0.2, CacheWrite5mPer1M: 2.0, CacheWrite1hPer1M: 2.0,
				LongContextThreshold: 200_000, LongContextInputPer1M: 4.0, LongContextOutputPer1M: 18.0,
				LongContextCacheReadPer1M: 0.4, LongContextCacheWrite5mPer1M: 4.0, LongContextCacheWrite1hPer1M: 4.0,
				ContextWindow: 1_000_000, MaxOutputTokens: 65_536,
			},
			"gemini-3-flash": {
				InputPer1M: 0.5, OutputPer1M: 3.0, CacheReadPer1M: 0.05, CacheWrite5mPer1M: 0.5, CacheWrite1hPer1M: 0.5,
				ContextWindow: 1_000_000, MaxOutputTokens: 65_536,
			},

			// DeepSeek & GLM families
			"deepseek-chat": {
				InputPer1M: 0.27, OutputPer1M: 1.1, CacheReadPer1M: 0.07, CacheWrite5mPer1M: 0.27, CacheWrite1hPer1M: 0.27,
				ContextWindow: 128_000, MaxOutputTokens: 8_192,
			},
			"deepseek-reasoner": {
				InputPer1M: 0.55, OutputPer1M: 2.19, CacheReadPer1M: 0.14, CacheWrite5mPer1M: 0.55, CacheWrite1hPer1M: 0.55,
				ContextWindow: 128_000, MaxOutputTokens: 64_000,
			},
			"glm-5": {
				InputPer1M: 1.0, OutputPer1M: 3.2, CacheReadPer1M: 0.2, CacheWrite5mPer1M: 1.0, CacheWrite1hPer1M: 1.0,
				ContextWindow: 200_000, MaxOutputTokens: 16_384,
			},
			"glm-4.7": {
				InputPer1M: 0.6, OutputPer1M: 2.2, CacheReadPer1M: 0.11, CacheWrite5mPer1M: 0.6, CacheWrite1hPer1M: 0.6,
				ContextWindow: 200_000, MaxOutputTokens: 16_384,
			},
			"glm-4.5": {
				InputPer1M: 0.6, OutputPer1M: 2.2, CacheReadPer1M: 0.11, CacheWrite5mPer1M: 0.6, CacheWrite1hPer1M: 0.6,
				ContextWindow: 200_000, MaxOutputTokens: 16_384,
			},
		},
	}
}
