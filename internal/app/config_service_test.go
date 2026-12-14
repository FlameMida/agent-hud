package app_test

import (
	"testing"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/jsonc"
	"github.com/FlameMida/agent-hud/internal/app"
)

func TestConfigServiceGetExactIntAndRFC6901Path(t *testing.T) {
	cfgDir := t.TempDir()
	store := jsonc.NewStore(cfgDir)
	svc := app.NewConfigService(store)

	if err := svc.Set("", false, []string{"/pricing/overrides/openai~1gpt-5.4/contextWindow=100000000"}); err != nil {
		t.Fatalf("Set RFC 6901 path failed: %v", err)
	}

	gotPtr, err := svc.Get("", "/pricing/overrides/openai~1gpt-5.4/contextWindow")
	if err != nil {
		t.Fatalf("Get RFC 6901 path failed: %v", err)
	}
	if gotPtr != "100000000" {
		t.Fatalf("Get RFC 6901 contextWindow = %q, want exact integer \"100000000\"", gotPtr)
	}

	if err := svc.Set("", false, []string{"pricing.overrides.gpt-5.4.contextWindow=100000000"}); err != nil {
		t.Fatalf("Set dot path failed: %v", err)
	}
	gotDot, err := svc.Get("", "pricing.overrides.gpt-5.4.contextWindow")
	if err != nil {
		t.Fatalf("Get dot path failed: %v", err)
	}
	if gotDot != "100000000" {
		t.Fatalf("Get dot path contextWindow = %q, want exact integer \"100000000\"", gotDot)
	}
}
