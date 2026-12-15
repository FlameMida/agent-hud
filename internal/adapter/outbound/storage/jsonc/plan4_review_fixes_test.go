package jsonc_test

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/jsonc"
)

func TestPlan4ReviewProjectSetAcquiresGlobalConfigLock(t *testing.T) {
	root := t.TempDir()
	cfgDir := filepath.Join(root, "cfg")
	wsDir := filepath.Join(root, "ws")
	_ = os.MkdirAll(cfgDir, 0o700)
	_ = os.MkdirAll(wsDir, 0o700)

	// Hold global config.jsonc.lock with live current PID.
	globalLock := filepath.Join(cfgDir, "config.jsonc.lock")
	if err := os.WriteFile(globalLock, []byte(fmt.Sprintf("%d-99999\n", os.Getpid())), 0o600); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Remove(globalLock) }()

	store := jsonc.NewStore(cfgDir)
	if err := store.Set(true, wsDir, map[string]string{"theme.name": "nord"}); err == nil {
		t.Fatalf("expected project Set to block/fail while global config.jsonc.lock is held")
	}
}
