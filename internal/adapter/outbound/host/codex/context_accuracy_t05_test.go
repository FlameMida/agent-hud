package codex_test

import (
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/host/codex"
	"github.com/FlameMida/agent-hud/internal/port"
)

func TestCodexT05DisklessNormalizerConfigTOMLProfilesNoBackCalcAndCoherentTokens(t *testing.T) {
	var _ port.DisklessNormalizer = codex.NewNormalizer()

	tmpCodex := t.TempDir()
	tomlCfg := `
# top-level config
model_context_window = 272_000
model_auto_compact_token_limit = 220_000

[profiles.work]
model_context_window = 400000
model_auto_compact_token_limit = 380000

[profiles.other]
model_context_window = 128000
`
	if err := os.WriteFile(filepath.Join(tmpCodex, "config.toml"), []byte(tomlCfg), 0o600); err != nil {
		t.Fatal(err)
	}

	// 1. Blocking/counting config reader verifies NormalizeDiskless performs ZERO disk IO.
	var readCalls atomic.Int32
	blockCh := make(chan struct{})
	blockingNorm := codex.NewNormalizer(codex.WithConfigFileReader(func(path string) ([]byte, error) {
		readCalls.Add(1)
		<-blockCh
		return os.ReadFile(path)
	}))

	rawWork := []byte(`{
		"config": {"profile": "work"},
		"thread": {
			"id": "thr-work",
			"model": {"id": "gpt-5.4", "provider": "openai"},
			"usage": {
				"context": {"context_window_size": 380000, "used_percentage": 20},
				"total": {
					"total_input_tokens": 100000,
					"cache_read_input_tokens": 0,
					"cache_write_input_tokens": 15000,
					"other_input_tokens": 85000,
					"output_tokens": 5000
				}
			}
		}
	}`)
	env := map[string]string{"CODEX_HOME": tmpCodex}

	stDiskless, err := blockingNorm.NormalizeDiskless(rawWork, env)
	close(blockCh)
	if err != nil {
		t.Fatalf("NormalizeDiskless error: %v", err)
	}
	if readCalls.Load() != 0 {
		t.Fatalf("NormalizeDiskless must perform ZERO config.toml reads, got %d", readCalls.Load())
	}
	if stDiskless.HostContextHints == nil || stDiskless.HostContextHints.CodexConfigWindow != 0 || !stDiskless.HostContextHints.CodexWindowIsUsable {
		t.Fatalf("diskless hints mismatch: %+v", stDiskless.HostContextHints)
	}
	// Missing used_tokens with used_percentage=20 MUST NOT back-calculate Used!
	if stDiskless.Context.Used != 0 || stDiskless.Context.HasHostUsed || !stDiskless.Context.UsedUnknown ||
		!stDiskless.Context.HasHostUsedPct || stDiskless.Context.HostUsedPct != 20 {
		t.Fatalf("Codex pct-only must NOT back-calculate Used: %+v", stDiskless.Context)
	}
	// Coherent write-only cache TokenStats.
	if stDiskless.Tokens == nil || !stDiskless.Tokens.HasUncachedInput || stDiskless.Tokens.UncachedInput != 85_000 ||
		stDiskless.Tokens.CacheWrite != 15_000 || stDiskless.Tokens.Input != 100_000 || stDiskless.Tokens.Total != 105_000 {
		t.Fatalf("Codex coherent write-only cache TokenStats mismatch: %+v", stDiskless.Tokens)
	}

	// 2. Normal Normalize reads [profiles.work] overrides cleanly.
	norm := codex.NewNormalizer()
	stWork, err := norm.Normalize(rawWork, env)
	if err != nil {
		t.Fatal(err)
	}
	if stWork.HostContextHints == nil || stWork.HostContextHints.CodexConfigWindow != 400_000 ||
		stWork.HostContextHints.CodexAutoCompactLimit != 380_000 || !stWork.HostContextHints.CodexWindowIsUsable {
		t.Fatalf("[profiles.work] hints mismatch: %+v", stWork.HostContextHints)
	}

	// 3. Default (no profile) reads top-level config.toml.
	rawDefault := []byte(`{"thread":{"id":"thr-def","usage":{"context":{"used_tokens":1000,"context_window_size":258400}}}}`)
	stDef, err := norm.Normalize(rawDefault, env)
	if err != nil {
		t.Fatal(err)
	}
	if stDef.HostContextHints == nil || stDef.HostContextHints.CodexConfigWindow != 272_000 ||
		stDef.HostContextHints.CodexAutoCompactLimit != 220_000 {
		t.Fatalf("top-level config.toml hints mismatch: %+v", stDef.HostContextHints)
	}
}
