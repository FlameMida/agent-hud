package custom_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/collector/custom"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/cache"
	"github.com/FlameMida/agent-hud/internal/domain/config"
	"github.com/FlameMida/agent-hud/internal/domain/hud"
)

func TestCustomCollectorNoWorkspaceIsolationAndCacheRedaction(t *testing.T) {
	cacheDir := t.TempDir()
	fc := cache.NewFileCache(cacheDir)
	runner := custom.NewRunner(fc)

	marker := filepath.Join(t.TempDir(), "should-not-exist")
	specs := map[string]config.CustomSegmentSpec{
		"d": {
			Command:    "touch '" + marker + "' && pwd",
			TimeoutMs:  1000,
			CacheTTLMs: 5000,
		},
	}
	active := map[string]struct{}{"custom:d": {}}

	// Seed a bogus empty-cwd cache entry to ensure RunCacheOnly ignores it too.
	_ = fc.WriteAtomic("custom", "d||"+specs["d"].Command, []byte("/leaked/dir"))

	// 1. Empty / whitespace-only CWD MUST skip both RunCacheOnly and Run/Collect.
	for _, emptyCWD := range []string{"", "   "} {
		res, missed := runner.RunCacheOnly(emptyCWD, specs, active, fc)
		if len(res) != 0 || len(missed) != 0 {
			t.Fatalf("RunCacheOnly(%q) = (res=%v, missed=%v), want (nil, nil)", emptyCWD, res, missed)
		}
		ran := runner.Run(context.Background(), emptyCWD, specs, active)
		if len(ran) != 0 {
			t.Fatalf("Run(%q) = %v, want nil", emptyCWD, ran)
		}
		if _, err := os.Stat(marker); err == nil {
			t.Fatalf("command executed for empty CWD %q", emptyCWD)
		}
	}

	// 2. Sensitive directory output MUST be redacted before returning and before writing disk cache.
	sensDir := filepath.Join(t.TempDir(), "a@example.com", "repo")
	if err := os.MkdirAll(sensDir, 0o700); err != nil {
		t.Fatal(err)
	}
	pwdSpecs := map[string]config.CustomSegmentSpec{
		"d": {
			Command:    "pwd",
			TimeoutMs:  1000,
			CacheTTLMs: 5000,
		},
	}
	out := runner.Run(context.Background(), sensDir, pwdSpecs, active)
	if out["d"] == "" {
		t.Fatalf("expected custom:d output, got %v", out)
	}
	if strings.Contains(out["d"], "a@example.com") {
		t.Fatalf("custom:d return value leaked email: %q", out["d"])
	}

	// Inspect raw cache files on disk to verify zero plaintext email.
	customCacheDir := filepath.Join(cacheDir, "buckets", "custom")
	entries, err := os.ReadDir(customCacheDir)
	if err != nil {
		// FileCache may store directly under cacheDir/custom
		customCacheDir = filepath.Join(cacheDir, "custom")
		entries, err = os.ReadDir(customCacheDir)
	}
	if err != nil || len(entries) == 0 {
		t.Fatalf("expected persisted custom cache file under %s (err=%v)", cacheDir, err)
	}
	for _, ent := range entries {
		if ent.IsDir() {
			continue
		}
		raw, rErr := os.ReadFile(filepath.Join(customCacheDir, ent.Name()))
		if rErr != nil {
			t.Fatal(rErr)
		}
		if strings.Contains(string(raw), "a@example.com") {
			t.Fatalf("persisted custom cache leaked plaintext email: %s", string(raw))
		}
	}

	// Cache-only hit must also return redacted output.
	cached, missed := runner.RunCacheOnly(sensDir, pwdSpecs, active, fc)
	if len(missed) != 0 || cached["d"] == "" || strings.Contains(cached["d"], "a@example.com") {
		t.Fatalf("RunCacheOnly hit invalid: cached=%v missed=%v", cached, missed)
	}

	// Direct Collector.Collect with empty CWD must also skip.
	col := custom.NewCollector(fc, pwdSpecs)
	st := hud.CanonicalState{Workspace: hud.WorkspaceInfo{CWD: ""}}
	if err := col.Collect(context.Background(), &st); err != nil {
		t.Fatalf("Collect empty: %v", err)
	}
	if len(st.Custom) != 0 {
		t.Fatalf("Collect with empty CWD populated Custom: %v", st.Custom)
	}
}
