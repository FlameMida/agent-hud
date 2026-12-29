package app_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/emitter/ansi"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/host/agy"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/i18n"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/cache"
	"github.com/FlameMida/agent-hud/internal/app"
	"github.com/FlameMida/agent-hud/internal/domain/config"
	"github.com/FlameMida/agent-hud/internal/domain/layout"
	"github.com/FlameMida/agent-hud/internal/port"
)

func TestAgyMixedQuotaWindowNormalizerArbitrationToIR(t *testing.T) {
	tmp := t.TempDir()
	now := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	nowFn := func() time.Time { return now }

	prof, _ := config.PresetProfile("full")
	prof.Locale = "en"

	tr, err := i18n.NewEmbedTranslator("")
	if err != nil {
		t.Fatal(err)
	}
	qStore := cache.NewQuotaSnapshotStore(tmp, 10*time.Minute)
	snapStore := cache.NewSessionSnapshotStoreWithClock(tmp, nowFn)

	svc := app.NewRenderService(
		map[string]port.HostNormalizer{"agy": agy.NewNormalizer()},
		staticConfigStore{profile: prof},
		nil,
		nil,
		qStore,
		layout.NewBuilder(tr),
		ansi.NewEmitter(),
		tr,
	)
	svc.SetSessionSnapshotStore(snapStore)
	svc.SetNowFn(nowFn)

	cwdJSON, err := json.Marshal(tmp)
	if err != nil {
		t.Fatal(err)
	}
	// Real Agy stdin carrying mixed standard + non-standard windows:
	// gemini-5h (20%), gemini-15h (45%), 3p-25h (15%), gemini-17d (60%, 2d4h reset).
	raw := []byte(`{
		"session_id": "agy-mixed-win",
		"cwd": ` + string(cwdJSON) + `,
		"model": {"id": "gemini-3-pro", "display_name": "Gemini 3 Pro"},
		"context_window": {"context_window_size": 1000000, "used_tokens": 100000},
		"quota": {
			"gemini-5h": {"remaining_fraction": 0.80, "reset_in_seconds": 3600},
			"gemini-15h": {"remaining_fraction": 0.55, "reset_in_seconds": 7200},
			"3p-25h": {"remaining_fraction": 0.85, "reset_in_seconds": 10800},
			"gemini-17d": {"remaining_fraction": 0.40, "reset_in_seconds": 187200}
		}
	}`)

	out, err := svc.Render(context.Background(), port.RenderRequest{
		HostID:        "agy",
		RawStdin:      raw,
		CWD:           tmp,
		WidthOverride: 140,
	})
	if err != nil {
		t.Fatalf("Render failed: %v", err)
	}
	plain := stripTestANSI(string(out))

	// Verify arbitration preserved all 4 distinct buckets without merging gemini-15h into gemini-5h.
	snap, ok := snapStore.LoadLatest("agy", "agy-mixed-win")
	if !ok {
		t.Fatal("missing saved Agy snapshot")
	}
	if len(snap.State.Quotas) != 4 {
		t.Fatalf("arbitration collapsed mixed windows: len=%d quotas=%+v", len(snap.State.Quotas), snap.State.Quotas)
	}
	seenIDs := map[string]bool{}
	for _, q := range snap.State.Quotas {
		seenIDs[q.ID] = true
	}
	for _, wantID := range []string{"gemini-5h", "gemini-15h", "3p-25h", "gemini-17d"} {
		if !seenIDs[wantID] {
			t.Errorf("arbitrated state missing bucket %q (got %+v)", wantID, snap.State.Quotas)
		}
	}

	// Verify final rendered output preserves all distinct labels & 2d4h reset precision.
	for _, want := range []string{"Gemini", "5h", "20%", "15h", "45%", "17d", "60%", "2d4h", "3P", "25h", "15%"} {
		if !strings.Contains(plain, want) {
			t.Errorf("rendered Agy output missing %q:\n%s", want, plain)
		}
	}
}
