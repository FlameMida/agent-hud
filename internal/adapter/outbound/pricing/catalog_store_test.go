package pricing_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	pricingadapter "github.com/FlameMida/agent-hud/internal/adapter/outbound/pricing"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/paths"
	domainpricing "github.com/FlameMida/agent-hud/internal/domain/pricing"
	"github.com/FlameMida/agent-hud/internal/port"
)

func TestAllDirectCacheWritersPricingCatalogRespectsExclusiveFlock(t *testing.T) {
	cacheDir := t.TempDir()
	cat := domainpricing.Catalog{
		SchemaVersion: 1,
		Source:        "test",
		UpdatedAtUnix: time.Now().Unix(),
		Models:        make(map[string]domainpricing.ModelPrice, 10),
	}
	for i := 0; i < 10; i++ {
		cat.Models[fmt.Sprintf("model-%d", i)] = domainpricing.ModelPrice{InputPer1M: 1, OutputPer1M: 2}
	}

	unlockEx, acq, err := paths.TryAcquireFileLock(paths.LifecycleCacheLockPath(cacheDir))
	if err != nil || !acq {
		t.Fatalf("acquire exclusive L2: acq=%v err=%v", acq, err)
	}
	store := pricingadapter.NewCatalogStore(cacheDir)
	if err := store.Save(cat); !errors.Is(err, port.ErrUninstallInProgress) {
		t.Fatalf("CatalogStore.Save under L2 EX = %v, want port.ErrUninstallInProgress", err)
	}
	if _, err := os.Stat(filepath.Join(cacheDir, "pricing-catalog.json")); err == nil {
		t.Fatalf("CatalogStore.Save wrote pricing-catalog.json while L2 EX held")
	}
	unlockEx()

	if err := store.Save(cat); err != nil {
		t.Fatalf("CatalogStore.Save after unlock: %v", err)
	}
	if _, err := os.Stat(filepath.Join(cacheDir, "pricing-catalog.json")); err != nil {
		t.Fatalf("CatalogStore.Save did not persist after unlock: %v", err)
	}
}

func TestPricingCatalog4MiBSymmetricReadWriteWithRealisticFullSample(t *testing.T) {
	// 1. Realistic 2,000-model sample with 80-byte IDs and all 13 ModelPrice fields populated.
	realistic := domainpricing.Catalog{
		SchemaVersion: 1,
		UpdatedAtUnix: time.Now().Unix(),
		Source:        "litellm+openrouter",
		Models:        make(map[string]domainpricing.ModelPrice, 2000),
	}
	idPrefix := strings.Repeat("provider-namespace/model-family-", 2) // 64 bytes
	for i := 0; i < 2000; i++ {
		id := fmt.Sprintf("%s%016d", idPrefix, i) // exact 80 bytes
		realistic.Models[id] = domainpricing.ModelPrice{
			InputPer1M:                   3.75,
			OutputPer1M:                  15.25,
			CacheReadPer1M:               0.375,
			CacheWrite5mPer1M:            4.6875,
			CacheWrite1hPer1M:            7.5,
			LongContextThreshold:         200000,
			LongContextInputPer1M:        7.5,
			LongContextOutputPer1M:       22.5,
			LongContextCacheReadPer1M:    0.75,
			LongContextCacheWrite5mPer1M: 9.375,
			LongContextCacheWrite1hPer1M: 15.0,
			ContextWindow:                1000000,
			MaxOutputTokens:              64000,
		}
	}
	encodedRealistic, err := json.Marshal(realistic)
	if err != nil {
		t.Fatalf("marshal realistic sample: %v", err)
	}
	headroom := float64(paths.MaxConfigFileBytes) / float64(len(encodedRealistic))
	t.Logf("2000-model full-field realistic catalog = %d bytes (%.2fx headroom under 4 MiB)", len(encodedRealistic), headroom)
	if headroom < 3.0 {
		t.Fatalf("expected >3x headroom under 4 MiB, got %.2fx (%d bytes)", headroom, len(encodedRealistic))
	}

	cacheDir := t.TempDir()
	store := pricingadapter.NewCatalogStore(cacheDir)
	if err := store.Save(realistic); err != nil {
		t.Fatalf("Save realistic catalog: %v", err)
	}
	loaded, ok := store.Load()
	if !ok || len(loaded.Models) != 2000 {
		t.Fatalf("Load realistic catalog: ok=%v len=%d", ok, len(loaded.Models))
	}

	// 2. Empty cacheDir must fail explicitly instead of returning nil.
	if err := pricingadapter.NewCatalogStore("").Save(realistic); err == nil {
		t.Fatalf("Save with empty cacheDir returned nil, want explicit error")
	}

	// 3. Exact 4 MiB read succeeds; 4 MiB + 1 read fails closed without truncated parse.
	baseCat := domainpricing.Catalog{
		SchemaVersion: 1,
		UpdatedAtUnix: time.Now().Unix(),
		Source:        "exact",
		Models:        make(map[string]domainpricing.ModelPrice, 10),
	}
	for i := 0; i < 10; i++ {
		baseCat.Models[fmt.Sprintf("m-%d", i)] = domainpricing.ModelPrice{InputPer1M: 1, OutputPer1M: 2}
	}
	baseJSON, err := json.Marshal(baseCat)
	if err != nil {
		t.Fatal(err)
	}
	exactBuf := append(append([]byte(nil), baseJSON...), bytesRepeat(' ', int(paths.MaxConfigFileBytes)-len(baseJSON))...)
	if int64(len(exactBuf)) != paths.MaxConfigFileBytes {
		t.Fatalf("exactBuf len=%d, want %d", len(exactBuf), paths.MaxConfigFileBytes)
	}
	exactDir := t.TempDir()
	exactPath := filepath.Join(exactDir, "pricing-catalog.json")
	if err := os.WriteFile(exactPath, exactBuf, 0o600); err != nil {
		t.Fatal(err)
	}
	exactStore := pricingadapter.NewCatalogStore(exactDir)
	if cat, ok := exactStore.Load(); !ok || len(cat.Models) != 10 {
		t.Fatalf("exact 4 MiB catalog Load failed: ok=%v len=%d", ok, len(cat.Models))
	}

	overBuf := append(append([]byte(nil), exactBuf...), ' ')
	if err := os.WriteFile(exactPath, overBuf, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, ok := pricingadapter.NewCatalogStore(exactDir).Load(); ok {
		t.Fatalf("4 MiB + 1 pricing-catalog.json unexpectedly loaded")
	}

	// 4. Symlink pricing-catalog.json rejected.
	if runtime.GOOS != "windows" {
		symDir := t.TempDir()
		realFile := filepath.Join(symDir, "real.json")
		if err := os.WriteFile(realFile, baseJSON, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(realFile, filepath.Join(symDir, "pricing-catalog.json")); err != nil {
			t.Fatal(err)
		}
		if _, ok := pricingadapter.NewCatalogStore(symDir).Load(); ok {
			t.Fatalf("symlink pricing-catalog.json unexpectedly loaded")
		}
	}

	// 5. Write-side > 4 MiB rejected with ErrFileTooLarge.
	hugeCat := domainpricing.Catalog{
		SchemaVersion: 1,
		UpdatedAtUnix: time.Now().Unix(),
		Source:        strings.Repeat("s", int(paths.MaxConfigFileBytes)),
		Models:        baseCat.Models,
	}
	hugeDir := t.TempDir()
	if err := pricingadapter.NewCatalogStore(hugeDir).Save(hugeCat); !errors.Is(err, paths.ErrFileTooLarge) {
		t.Fatalf("Save oversized catalog: err=%v, want paths.ErrFileTooLarge", err)
	}
	if _, err := os.Stat(filepath.Join(hugeDir, "pricing-catalog.json")); !os.IsNotExist(err) {
		t.Fatalf("oversized catalog file should not exist on disk: err=%v", err)
	}
}

func bytesRepeat(b byte, count int) []byte {
	out := make([]byte, count)
	for i := range out {
		out[i] = b
	}
	return out
}
