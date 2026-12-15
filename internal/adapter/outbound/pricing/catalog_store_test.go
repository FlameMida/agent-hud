package pricing_test

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	pricingadapter "github.com/FlameMida/agent-hud/internal/adapter/outbound/pricing"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/paths"
	domainpricing "github.com/FlameMida/agent-hud/internal/domain/pricing"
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
	if err := store.Save(cat); err != nil {
		t.Fatalf("CatalogStore.Save under L2 EX should degrade cleanly, got %v", err)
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
