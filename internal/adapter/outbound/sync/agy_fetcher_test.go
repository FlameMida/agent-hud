package sync_test

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	syncadapter "github.com/FlameMida/agent-hud/internal/adapter/outbound/sync"
)

func TestAgyQuotaFetcherPrePostAuthAndRedaction(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell mock script test requires POSIX sh")
	}

	dir := t.TempDir()
	cacheDir := filepath.Join(dir, "cache")
	binPath := filepath.Join(dir, "fake-agy")

	script := `#!/bin/sh
if [ "$1" = "login" ] && [ "$2" = "--status" ]; then
  echo "Signed in as alice@corp.example (Pro)"
  exit 0
fi
if [ "$1" = "usage" ] && [ "$2" = "--json" ]; then
  echo '{"status":"SUCCESS","command":{"data":{"groups":[{"label":"Gemini","buckets":[{"id":"gemini-5h","remaining_fraction":0.7,"reset_time":"2026-12-14T18:00:00Z"}]}]}}}'
  exit 0
fi
echo "secret-stderr-should-never-leak" >&2
exit 1
`
	if err := os.WriteFile(binPath, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}

	fetcher := syncadapter.NewAgyQuotaFetcher(
		syncadapter.WithAgyBinary(binPath),
		syncadapter.WithCacheDir(cacheDir),
	)
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	res, err := fetcher.FetchAgyQuota(context.Background(), "", now)
	if err != nil {
		t.Fatalf("FetchAgyQuota failed: %v (res=%+v)", err, res)
	}
	if !strings.HasPrefix(res.ScopeKey, "agy-") || len(res.ScopeKey) != 16 {
		t.Fatalf("unexpected ScopeKey %q", res.ScopeKey)
	}
	if strings.Contains(res.ScopeLabel, "alice") || strings.Contains(res.ScopeLabel, res.ScopeKey[4:]) {
		t.Fatalf("ScopeLabel leaked email or raw 12-hex hash: %q", res.ScopeLabel)
	}
	if len(res.Buckets) != 1 || res.Buckets[0].ID != "gemini-5h" || !res.Buckets[0].Authoritative {
		t.Fatalf("unexpected buckets: %+v", res.Buckets)
	}
}
