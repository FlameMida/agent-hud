package app_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/collector/transcript"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/emitter/ansi"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/emitter/uitree"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/host/agy"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/host/claude"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/host/codex"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/host/pi"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/i18n"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/cache"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/jsonc"
	"github.com/FlameMida/agent-hud/internal/app"
	"github.com/FlameMida/agent-hud/internal/domain/hud"
	"github.com/FlameMida/agent-hud/internal/domain/layout"
	"github.com/FlameMida/agent-hud/internal/port"
)

func TestCrossHostQuotaSharingAndAgyAccountIsolationRandomPermutationsRace(t *testing.T) {
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	nowFn := func() time.Time { return now }
	reset5h := now.Add(3 * time.Hour).Unix()
	reset7d := now.Add(4 * 24 * time.Hour).Unix()

	t.Run("ClaudePiAnthropicSharedQuotaRandomPermutations", func(t *testing.T) {
		baseObs := []hud.QuotaObservation{
			{BucketID: "5h", Label: "5h", UsedPct: 22, HasPct: true, ResetSource: "absolute", ResetAtUnix: reset5h, ObservedAtUnix: now.Unix() - 30, SavedAtUnix: now.Unix() - 30, SourceKind: hud.QuotaSourcePassive},
			{BucketID: "5h", Label: "5h", UsedPct: 68, HasPct: true, ResetSource: "absolute", ResetAtUnix: reset5h + 60, ObservedAtUnix: now.Unix() - 10, SavedAtUnix: now.Unix() - 10, SourceKind: hud.QuotaSourceExplicit},
			{BucketID: "5h", Label: "5h", UsedPct: 45, HasPct: true, ResetSource: "absolute", ResetAtUnix: reset5h + 120, ObservedAtUnix: now.Unix() - 20, SavedAtUnix: now.Unix() - 20, SourceKind: hud.QuotaSourcePassive},
			{BucketID: "7d", Label: "7d", UsedPct: 31, HasPct: true, ResetSource: "absolute", ResetAtUnix: reset7d, ObservedAtUnix: now.Unix() - 15, SavedAtUnix: now.Unix() - 15, SourceKind: hud.QuotaSourceExplicit},
		}

		rng := rand.New(rand.NewSource(20261214))
		var ref5h, ref7d float64
		for trial := 0; trial < 12; trial++ {
			cacheDir := filepath.Join(t.TempDir(), fmt.Sprintf("perm-%d", trial))
			cfgDir := filepath.Join(t.TempDir(), fmt.Sprintf("cfg-%d", trial))
			cfgStore := jsonc.NewStore(cfgDir)
			quotaSnap := cache.NewQuotaSnapshotStore(cacheDir, 5*time.Minute)
			tr, _ := i18n.NewEmbedTranslator("")

			perm := make([]hud.QuotaObservation, len(baseObs))
			copy(perm, baseObs)
			rng.Shuffle(len(perm), func(i, j int) { perm[i], perm[j] = perm[j], perm[i] })

			// Concurrent saves under -race across random permutations.
			var wg sync.WaitGroup
			for _, ob := range perm {
				ob := ob
				wg.Add(1)
				go func() {
					defer wg.Done()
					if _, sErr := quotaSnap.SaveArbitrated("provider-anthropic", []hud.QuotaObservation{ob}, now); sErr != nil {
						t.Errorf("trial %d SaveArbitrated(%s) failed: %v", trial, ob.BucketID, sErr)
					}
				}()
			}
			wg.Wait()

			// Pi Anthropic render MUST inherit Claude's arbitrated provider-anthropic snapshot!
			svc := app.NewRenderService(
				map[string]port.HostNormalizer{
					"claude": claude.NewNormalizer(),
					"pi":     pi.NewNormalizer(),
				},
				cfgStore,
				nil,
				nil,
				quotaSnap,
				layout.NewBuilder(tr),
				ansi.NewEmitter(),
				tr,
			)
			svc.SetNowFn(nowFn)

			piStdin := `{"session_id":"pi-anth","model":{"id":"claude-sonnet-4","display_name":"Sonnet 4","provider":"anthropic"}}`
			out, err := svc.Render(context.Background(), port.RenderRequest{
				HostID:        "pi",
				RawStdin:      []byte(piStdin),
				WidthOverride: 140,
			})
			if err != nil {
				t.Fatalf("trial %d Pi render failed: %v", trial, err)
			}
			plain := string(out)
			if !strings.Contains(plain, "68%") || !strings.Contains(plain, "31%") {
				t.Fatalf("trial %d Pi Anthropic did not inherit arbitrated 68%%/31%% snapshot: %q", trial, plain)
			}

			fresh, ok := quotaSnap.LoadFresh("provider-anthropic", now)
			if !ok || len(fresh) != 2 {
				t.Fatalf("trial %d expected 2 fresh buckets on provider-anthropic, got ok=%v len=%d", trial, ok, len(fresh))
			}
			got5h, got7d := fresh[0].Ratio.UsedPct, fresh[1].Ratio.UsedPct
			if trial == 0 {
				ref5h, ref7d = got5h, got7d
			} else if got5h != ref5h || got7d != ref7d {
				t.Fatalf("trial %d permutation diverged: got (%.1f, %.1f), want (%.1f, %.1f)", trial, got5h, got7d, ref5h, ref7d)
			}
		}
	})

	t.Run("CodexPiOpenAISharedWithResetAtUnixAndOpenAICodexIsolated", func(t *testing.T) {
		rng := rand.New(rand.NewSource(998877))
		for trial := 0; trial < 8; trial++ {
			tmp := t.TempDir()
			cfgStore := jsonc.NewStore(filepath.Join(tmp, "cfg"))
			quotaSnap := cache.NewQuotaSnapshotStore(filepath.Join(tmp, "cache"), 5*time.Minute)
			tr, _ := i18n.NewEmbedTranslator("")

			svc := app.NewRenderService(
				map[string]port.HostNormalizer{
					"codex": codex.NewNormalizer(),
					"pi":    pi.NewNormalizer(),
				},
				cfgStore,
				nil,
				nil,
				quotaSnap,
				layout.NewBuilder(tr),
				ansi.NewEmitter(),
				tr,
			)
			svc.SetNamedEmitter("uitree", uitree.NewEmitter())
			svc.SetNowFn(nowFn)

			// Verify Pi openai-codex with inline 77% quota renders 77% cleanly AND NEVER contaminates provider-openai!
			piCodexWithInline, err := svc.Render(context.Background(), port.RenderRequest{
				HostID:        "pi",
				RawStdin:      []byte(fmt.Sprintf(`{"session_id":"pi-oai-codex-inline","model":{"id":"gpt-5.4","display_name":"GPT-5.4","provider":"openai-codex"},"rate_limit_observed_at_ms":%d,"rate_limit_headers":{"x-ratelimit-limit-requests":"100","x-ratelimit-remaining-requests":"23","x-ratelimit-reset-requests":"3h"}}`, now.UnixMilli())),
				WidthOverride: 140,
			})
			if err != nil {
				t.Fatalf("pi openai-codex inline render: %v", err)
			}
			if !strings.Contains(string(piCodexWithInline), "77%") {
				t.Fatalf("trial %d Pi openai-codex expected own inline 77%%, got: %q", trial, string(piCodexWithInline))
			}

			// Concurrent Codex (explicit absolute ResetAtUnix) renders in random order.
			codexPayloads := []string{
				fmt.Sprintf(`{"app":{"cli_version":"0.174.0"},"account":{"rate_limits":[{"limit_id":"codex","primary_limit":{"used_percent":41,"window_minutes":300,"resets_at":%d},"secondary_limit":{"used_percent":19,"window_minutes":10080,"resets_at":%d}}]},"thread":{"id":"codex-t1","model":{"id":"gpt-5.4","display_name":"GPT-5.4","provider":"openai"}}}`, reset5h, reset7d),
				fmt.Sprintf(`{"app":{"cli_version":"0.174.0"},"account":{"rate_limits":[{"limit_id":"codex","primary_limit":{"used_percent":54,"window_minutes":300,"resets_at":%d},"secondary_limit":{"used_percent":19,"window_minutes":10080,"resets_at":%d}}]},"thread":{"id":"codex-t2","model":{"id":"gpt-5.4","display_name":"GPT-5.4","provider":"openai"}}}`, reset5h+30, reset7d),
			}
			rng.Shuffle(len(codexPayloads), func(i, j int) { codexPayloads[i], codexPayloads[j] = codexPayloads[j], codexPayloads[i] })

			var wg sync.WaitGroup
			for _, pl := range codexPayloads {
				pl := pl
				wg.Add(1)
				go func() {
					defer wg.Done()
					_, _ = svc.Render(context.Background(), port.RenderRequest{
						HostID:   "codex",
						RawStdin: []byte(pl),
						Format:   "uitree",
					})
				}()
			}
			wg.Wait()

			// Verify provider-openai has Codex's ResetAtUnix preserved and converged to 54% (NOT contaminated by 77%).
			openaiBuckets, ok := quotaSnap.LoadFresh("provider-openai", now)
			if !ok || len(openaiBuckets) < 2 {
				t.Fatalf("trial %d expected provider-openai buckets, got ok=%v len=%d", trial, ok, len(openaiBuckets))
			}
			if openaiBuckets[0].Ratio.UsedPct != 54 || openaiBuckets[0].ResetAtUnix == 0 {
				t.Fatalf("trial %d provider-openai primary = %+v, want UsedPct=54 with non-zero ResetAtUnix", trial, openaiBuckets[0])
			}

			// Pi openai MUST see provider-openai (54%), NOT openai-codex (77%)!
			piOpenAI, err := svc.Render(context.Background(), port.RenderRequest{
				HostID:        "pi",
				RawStdin:      []byte(`{"session_id":"pi-oai","model":{"id":"gpt-5.4","display_name":"GPT-5.4","provider":"openai"}}`),
				WidthOverride: 140,
			})
			if err != nil {
				t.Fatalf("pi openai render: %v", err)
			}
			if !strings.Contains(string(piOpenAI), "54%") || strings.Contains(string(piOpenAI), "77%") {
				t.Fatalf("trial %d Pi openai expected 54%% and NOT 77%%, got: %q", trial, string(piOpenAI))
			}

			// Pi openai-codex without inline quota MUST stay strictly independent and NOT inherit provider-openai's 54%!
			piCodex, err := svc.Render(context.Background(), port.RenderRequest{
				HostID:        "pi",
				RawStdin:      []byte(`{"session_id":"pi-oai-codex","model":{"id":"gpt-5.4","display_name":"GPT-5.4","provider":"openai-codex"}}`),
				WidthOverride: 140,
			})
			if err != nil {
				t.Fatalf("pi openai-codex render: %v", err)
			}
			if strings.Contains(string(piCodex), "54%") {
				t.Fatalf("trial %d Pi openai-codex must stay isolated and NOT inherit provider-openai 54%%, got: %q", trial, string(piCodex))
			}
		}
	})

	t.Run("AgyAccountABIsolationWithNonBYOMTranscriptProofRace", func(t *testing.T) {
		tmp := t.TempDir()
		cfgStore := jsonc.NewStore(filepath.Join(tmp, "cfg"))
		cacheDir := filepath.Join(tmp, "cache")
		fileCache := cache.NewFileCache(cacheDir)
		quotaSnap := cache.NewQuotaSnapshotStore(cacheDir, 5*time.Minute)
		tr, _ := i18n.NewEmbedTranslator("")

		txPathA := filepath.Join(tmp, "agy-acct-a.jsonl")
		txPathB := filepath.Join(tmp, "agy-acct-b.jsonl")
		txPathBYOM := filepath.Join(tmp, "agy-acct-byom.jsonl")
		nonBYOMLine := `{"step_index":1,"type":"PLANNER_RESPONSE","status":"DONE","created_at":"2026-12-14T12:00:00Z","model":"MODEL_PLACEHOLDER_M37","input_tokens":500,"output_tokens":120}` + "\n"
		byomLine := `{"step_index":1,"type":"PLANNER_RESPONSE","status":"DONE","created_at":"2026-12-14T12:00:00Z","model":"MODEL_ALPHA_BYOM","input_tokens":500,"output_tokens":120}` + "\n"
		for p, content := range map[string]string{
			txPathA:    nonBYOMLine,
			txPathB:    nonBYOMLine,
			txPathBYOM: byomLine,
		} {
			if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
		}

		txCol := transcript.NewCollector(fileCache, transcript.WithNowFn(nowFn))
		svc := app.NewRenderService(
			map[string]port.HostNormalizer{"agy": agy.NewNormalizer()},
			cfgStore,
			[]port.Collector{txCol},
			nil,
			quotaSnap,
			layout.NewBuilder(tr),
			ansi.NewEmitter(),
			tr,
		)
		svc.SetNowFn(nowFn)

		emailA := "alice@example.com"
		emailB := "bob@example.com"
		emailC := "carol-byom@example.com"
		hashPrefix := func(email string) string {
			s := sha256.Sum256([]byte(strings.ToLower(strings.TrimSpace(email))))
			return "agy-" + hex.EncodeToString(s[:])[:12]
		}
		scopeA := hashPrefix(emailA)
		scopeB := hashPrefix(emailB)
		scopeC := hashPrefix(emailC)

		makeAgyStdin := func(sid, email, txPath string, remainingFrac float64) []byte {
			doc := map[string]any{
				"session_id":      sid,
				"transcript_path": txPath,
				"email":           email,
				"plan_tier":       "PRO",
				"model":           map[string]any{"id": "MODEL_PLACEHOLDER_M37", "display_name": "Gemini 3 Pro"},
				"quota": map[string]any{
					"gemini-5h": map[string]any{
						"remaining_fraction": remainingFrac,
						"reset_time":         time.Unix(reset5h, 0).UTC().Format(time.RFC3339),
					},
				},
			}
			b, _ := json.Marshal(doc)
			return b
		}

		// Concurrent renders for Account A (80% used = 0.20 remaining), Account B (20% used = 0.80 remaining),
		// and Account C (BYOM transcript -> must clear buckets and NEVER write named subscription snapshot).
		var wg sync.WaitGroup
		type call struct {
			name    string
			payload []byte
		}
		calls := []call{
			{"A1", makeAgyStdin("agy-a1", emailA, txPathA, 0.20)},
			{"B1", makeAgyStdin("agy-b1", emailB, txPathB, 0.80)},
			{"C1", makeAgyStdin("agy-c1", emailC, txPathBYOM, 0.50)},
			{"A2", makeAgyStdin("agy-a2", emailA, txPathA, 0.20)},
			{"B2", makeAgyStdin("agy-b2", emailB, txPathB, 0.80)},
		}
		outs := make([]string, len(calls))
		for i, c := range calls {
			i, c := i, c
			wg.Add(1)
			go func() {
				defer wg.Done()
				out, err := svc.Render(context.Background(), port.RenderRequest{
					HostID:        "agy",
					RawStdin:      c.payload,
					WidthOverride: 140,
				})
				if err != nil {
					t.Errorf("call %s failed: %v", c.name, err)
					return
				}
				outs[i] = string(out)
			}()
		}
		wg.Wait()

		// Verify strict per-account isolation on disk and zero sensitive leakage in output!
		qA, okA := quotaSnap.LoadFresh(scopeA, now)
		qB, okB := quotaSnap.LoadFresh(scopeB, now)
		_, okC := quotaSnap.LoadFresh(scopeC, now)

		if !okA || len(qA) == 0 || math.Abs(qA[0].Ratio.UsedPct-80) > 1e-6 {
			t.Fatalf("Account A (%s) expected 80%% quota, got ok=%v buckets=%+v", scopeA, okA, qA)
		}
		if !okB || len(qB) == 0 || math.Abs(qB[0].Ratio.UsedPct-20) > 1e-6 {
			t.Fatalf("Account B (%s) expected 20%% quota, got ok=%v buckets=%+v", scopeB, okB, qB)
		}
		if okC {
			t.Fatalf("Account C (BYOM transcript) MUST NOT write named subscription quota snapshot %s", scopeC)
		}

		for i, out := range outs {
			for _, bad := range []string{emailA, emailB, emailC, scopeA, scopeB, scopeC} {
				if strings.Contains(out, bad) {
					t.Fatalf("call %s leaked sensitive value %q in HUD output: %q", calls[i].name, bad, out)
				}
			}
		}
	})

	t.Run("ConcurrentLedgerV2MultiSessionAndDownwardCorrectionPermutationsRace", func(t *testing.T) {
		day := now.UTC().Format("2006-01-02")
		// 4 sessions across hosts, including a high-trust downward correction on s-claude ($4.00 -> $2.50).
		type step struct {
			id      string
			commits []port.LedgerOutboxCommit
		}
		groups := []step{
			{
				id: "claude:s1",
				commits: []port.LedgerOutboxCommit{
					{CommitID: "c-1", SessionID: "claude:s1", UTCDay: day, TotalNano: cache.USDToNano(4.00), TrustTier: 1, SourceGen: 1},
					{CommitID: "c-2", PrevCommitID: "c-1", SessionID: "claude:s1", UTCDay: day, TotalNano: cache.USDToNano(2.50), TrustTier: 4, SourceGen: 1, ForceFlush: true},
				},
			},
			{
				id: "codex:s2",
				commits: []port.LedgerOutboxCommit{
					{CommitID: "x-1", SessionID: "codex:s2", UTCDay: day, TotalNano: cache.USDToNano(1.25), TrustTier: 3, SourceGen: 1},
				},
			},
			{
				id: "pi:s3",
				commits: []port.LedgerOutboxCommit{
					{CommitID: "p-1", SessionID: "pi:s3", UTCDay: day, TotalNano: cache.USDToNano(0.75), TrustTier: 2, SourceGen: 1},
				},
			},
			{
				id: "agy:s4",
				commits: []port.LedgerOutboxCommit{
					{CommitID: "a-1", SessionID: "agy:s4", UTCDay: day, TotalNano: cache.USDToNano(0.50), TrustTier: 2, SourceGen: 1},
				},
			},
		}

		rng := rand.New(rand.NewSource(424242))
		for trial := 0; trial < 8; trial++ {
			cacheDir := filepath.Join(t.TempDir(), fmt.Sprintf("ledger-%d", trial))
			ledger := cache.NewCostLedger(cacheDir)

			perm := make([]step, len(groups))
			copy(perm, groups)
			rng.Shuffle(len(perm), func(i, j int) { perm[i], perm[j] = perm[j], perm[i] })

			var wg sync.WaitGroup
			for _, g := range perm {
				g := g
				wg.Add(1)
				go func() {
					defer wg.Done()
					if _, _, _, err := ledger.ApplyOutboxBatch(g.commits, now); err != nil {
						t.Errorf("trial %d ApplyOutboxBatch(%s): %v", trial, g.id, err)
					}
				}()
			}
			wg.Wait()
			if err := ledger.FlushWithContext(context.Background(), now); err != nil {
				t.Fatalf("trial %d flush: %v", trial, err)
			}

			// Expected deterministic total across ALL permutations: 2.50 + 1.25 + 0.75 + 0.50 = 5.00 USD!
			fresh := cache.NewCostLedger(cacheDir)
			todayUSD, weekUSD, count := fresh.Summarize(now)
			if math.Abs(todayUSD-5.00) > 1e-6 || math.Abs(weekUSD-5.00) > 1e-6 || count != 4 {
				t.Fatalf("trial %d permutation diverged: today=%.6f week=%.6f count=%d, want 5.00/5.00/4", trial, todayUSD, weekUSD, count)
			}
		}
	})
}
