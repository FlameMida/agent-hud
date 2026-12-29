package transcript_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/collector/transcript"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/cache"
	"github.com/FlameMida/agent-hud/internal/domain/hud"
	"github.com/FlameMida/agent-hud/internal/port"
)

func TestTranscriptT05ClaudeExplicitZeroBlocksBackfillAndWriteOnlyCache(t *testing.T) {
	tmp := t.TempDir()
	txPath := filepath.Join(tmp, "claude-t05.jsonl")
	raw := `{"type":"assistant","timestamp":"2026-12-14T10:00:00Z","message":{"id":"m1","role":"assistant","model":"claude-sonnet-5","usage":{"input_tokens":50000,"cache_creation_input_tokens":100000,"cache_read_input_tokens":0,"output_tokens":200}}}` + "\n"
	if err := os.WriteFile(txPath, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}

	col := transcript.NewCollector(cache.NewFileCache(filepath.Join(tmp, "cache")))

	// 1. Claude stdin current_usage=null, used_percentage=0 -> UsedUnknown=true + HostUsedPct=0, HasHostUsedPct=true.
	// MUST block old 150k transcript backfill while still populating write-only cache TokenStats!
	stZeroPct := &hud.CanonicalState{
		HostID:    "claude",
		Model:     hud.ModelInfo{ID: "claude-sonnet-5"},
		Workspace: hud.WorkspaceInfo{TranscriptPath: txPath},
		Context: hud.MetricRatio{
			Used:           0,
			Limit:          200_000,
			HasLimit:       true,
			UsedPct:        0,
			HasPct:         true,
			UsedUnknown:    true,
			HasHostUsed:    false,
			HasHostUsedPct: true,
			HostUsedPct:    0,
			LimitSource:    "host",
			PctSource:      "host",
		},
	}
	if err := col.Collect(context.Background(), stZeroPct); err != nil {
		t.Fatalf("Collect failed: %v", err)
	}
	if stZeroPct.Context.Used != 0 || !stZeroPct.Context.UsedUnknown || stZeroPct.Context.UsedPct != 0 {
		t.Fatalf("explicit 0%% MUST block 150k backfill, got %+v", stZeroPct.Context)
	}
	// Write-only cache (CacheRead==0, CacheWrite==100000) MUST be preserved with coherent Layer 1 totals.
	if stZeroPct.Tokens == nil || !stZeroPct.Tokens.HasUncachedInput ||
		stZeroPct.Tokens.UncachedInput != 50_000 || stZeroPct.Tokens.CacheWrite != 100_000 ||
		stZeroPct.Tokens.CacheRead != 0 || stZeroPct.Tokens.Input != 150_000 || stZeroPct.Tokens.Total != 150_200 {
		t.Fatalf("write-only cache coherent TokenStats mismatch: %+v", stZeroPct.Tokens)
	}
}

func TestTranscriptT05CodexReasoningDedupModelSwitchCompactionAndAlignedPrefixHash(t *testing.T) {
	t.Run("hybrid_fixture_full_incremental_reversed_duplicate_and_last_only_reasoning_dedup", func(t *testing.T) {
		hybridRaw, err := os.ReadFile(filepath.Join("testdata", "codex_rollout_hybrid.jsonl"))
		if err != nil {
			t.Fatalf("read hybrid fixture: %v", err)
		}
		lines := bytes.Split(bytes.TrimRight(hybridRaw, "\n"), []byte("\n"))

		runScan := func(content []byte, splitAt int) *hud.CanonicalState {
			dir := t.TempDir()
			p := filepath.Join(dir, "rollout-tid-hybrid-1.jsonl")
			fc := cache.NewFileCache(filepath.Join(dir, "cache"))
			col := transcript.NewCollector(fc)
			if splitAt > 0 && splitAt < len(content) {
				if err := os.WriteFile(p, content[:splitAt], 0o600); err != nil {
					t.Fatal(err)
				}
				st1 := &hud.CanonicalState{HostID: "codex", Workspace: hud.WorkspaceInfo{SessionID: "tid-hybrid-1", TranscriptPath: p}}
				_ = col.Collect(context.Background(), st1)
			}
			if err := os.WriteFile(p, content, 0o600); err != nil {
				t.Fatal(err)
			}
			st := &hud.CanonicalState{HostID: "codex", Workspace: hud.WorkspaceInfo{SessionID: "tid-hybrid-1", TranscriptPath: p}}
			if err := col.Collect(context.Background(), st); err != nil {
				t.Fatal(err)
			}
			return st
		}

		// Full
		stFull := runScan(hybridRaw, 0)
		if stFull.Tokens == nil || stFull.Tokens.Reasoning != 200 {
			t.Fatalf("hybrid full Reasoning = %+v, want 200", stFull.Tokens)
		}

		// Incremental (split right after line 11)
		splitIdx := bytes.Index(hybridRaw, []byte(`"ordinal":12`))
		stInc := runScan(hybridRaw, splitIdx)
		if stInc.Tokens == nil || stInc.Tokens.Reasoning != 200 {
			t.Fatalf("hybrid incremental Reasoning = %+v, want 200", stInc.Tokens)
		}

		// Reversed order (line 12 before line 11) + duplicate token_count + last_token_usage-only line
		rev := make([][]byte, 0, len(lines)+2)
		rev = append(rev, lines[:10]...)
		rev = append(rev, lines[11], lines[10], lines[10]) // line12, line11, dup line11
		rev = append(rev, []byte(`{"ordinal":14,"type":"event_msg","timestamp":"2026-12-14T10:00:26Z","payload":{"type":"token_count","info":{"last_token_usage":{"input_tokens":1000,"output_tokens":50,"reasoning_output_tokens":999}}}}`))
		rev = append(rev, lines[12])
		revRaw := append(bytes.Join(rev, []byte("\n")), '\n')
		stRev := runScan(revRaw, 0)
		if stRev.Tokens == nil || stRev.Tokens.Reasoning != 200 {
			t.Fatalf("reversed+dup+last_only Reasoning = %+v, want 200", stRev.Tokens)
		}
	})

	t.Run("non_64B_aligned_secret_tail_zero_residue_and_incremental_full_sha256_parity", func(t *testing.T) {
		dir := t.TempDir()
		p := filepath.Join(dir, "rollout-secret.jsonl")
		fc := cache.NewFileCache(filepath.Join(dir, "cache"))
		col := transcript.NewCollector(fc)

		const secret = "sk-ant-secret987654321"
		var buf bytes.Buffer
		buf.WriteString(`{"ordinal":1,"type":"session_meta","timestamp":"2026-12-14T10:00:00Z","payload":{"id":"tid-sec"}}` + "\n")
		filler := `{"ordinal":2,"type":"event_msg","timestamp":"2026-12-14T10:00:01Z","payload":{"type":"note","output":"` + strings.Repeat("a", 200) + `"}}` + "\n"
		for buf.Len()+len(filler) < 102360 {
			buf.WriteString(filler)
		}
		// Craft final line so total length is EXACTLY 102437 (102437 % 64 == 37 != 0) with secret inside the unaligned tail [102400..102437).
		prefixLine := `{"ordinal":999,"type":"note","text":"`
		suffixLine := secret + `"}` + "\n"
		padNeed := 102437 - buf.Len() - len(prefixLine) - len(suffixLine)
		if padNeed < 0 {
			t.Fatalf("unexpected padNeed=%d", padNeed)
		}
		buf.WriteString(prefixLine + strings.Repeat("x", padNeed) + suffixLine)
		if buf.Len() != 102437 {
			t.Fatalf("initial length = %d, want 102437", buf.Len())
		}
		part1 := append([]byte(nil), buf.Bytes()...)
		if err := os.WriteFile(p, part1, 0o600); err != nil {
			t.Fatal(err)
		}

		st1 := &hud.CanonicalState{HostID: "codex", Workspace: hud.WorkspaceInfo{SessionID: "tid-sec", TranscriptPath: p}}
		if err := col.Collect(context.Background(), st1); err != nil {
			t.Fatal(err)
		}
		wantSHA1 := sha256.Sum256(part1)
		if st1.RolloutPrefixFullSHA256 != hex.EncodeToString(wantSHA1[:]) {
			t.Fatalf("part1 RolloutPrefixFullSHA256 = %q, want %x", st1.RolloutPrefixFullSHA256, wantSHA1)
		}

		// Inspect raw persisted cursor JSON AND decoded AlignedPrefixHashState!
		rawCur, _, hit := fc.Read("transcript", p)
		if !hit || len(rawCur) == 0 {
			t.Fatal("expected persisted cursor JSON in cache")
		}
		if bytes.Contains(rawCur, []byte(secret)) {
			t.Fatalf("persisted cursor JSON leaked secret %q!", secret)
		}
		var cur transcript.CursorState
		if err := json.Unmarshal(rawCur, &cur); err != nil {
			t.Fatalf("unmarshal cursor: %v", err)
		}
		if cur.AlignedPrefixOffset != 102400 || cur.AlignedPrefixOffset%64 != 0 {
			t.Fatalf("AlignedPrefixOffset = %d, want 102400 (multiple of 64)", cur.AlignedPrefixOffset)
		}
		if len(cur.AlignedPrefixHashState) != 108 {
			t.Fatalf("len(AlignedPrefixHashState) = %d, want 108", len(cur.AlignedPrefixHashState))
		}
		for i := 36; i < 100; i++ {
			if cur.AlignedPrefixHashState[i] != 0 {
				t.Fatalf("AlignedPrefixHashState[%d] = 0x%02x, want 0x00 (zero residual buffer!)", i, cur.AlignedPrefixHashState[i])
			}
		}

		// Append to exact length 102599 and verify incremental SHA-256 matches full file SHA-256 byte-for-byte.
		addLinePfx := `{"ordinal":1000,"type":"event_msg","payload":{"type":"token_count","info":{"last_token_usage":{"total_tokens":42000}}},"pad":"`
		addLineSfx := `"}` + "\n"
		addPad := (102599 - 102437) - len(addLinePfx) - len(addLineSfx)
		if addPad < 0 {
			t.Fatalf("addPad = %d", addPad)
		}
		part2 := append(append([]byte(nil), part1...), []byte(addLinePfx+strings.Repeat("z", addPad)+addLineSfx)...)
		if len(part2) != 102599 {
			t.Fatalf("part2 len = %d, want 102599", len(part2))
		}
		if err := os.WriteFile(p, part2, 0o600); err != nil {
			t.Fatal(err)
		}

		st2 := &hud.CanonicalState{HostID: "codex", Workspace: hud.WorkspaceInfo{SessionID: "tid-sec", TranscriptPath: p}}
		if err := col.Collect(context.Background(), st2); err != nil {
			t.Fatal(err)
		}
		wantSHA2 := sha256.Sum256(part2)
		if st2.RolloutPrefixFullSHA256 != hex.EncodeToString(wantSHA2[:]) {
			t.Fatalf("incremental RolloutPrefixFullSHA256 = %q, want %x", st2.RolloutPrefixFullSHA256, wantSHA2)
		}
		if st2.RolloutContextUsed != 42_000 || !st2.RolloutContextEstimated || !st2.HasRolloutContext {
			t.Fatalf("post-compaction total_tokens estimate mismatch: Used=%d Est=%v Has=%v", st2.RolloutContextUsed, st2.RolloutContextEstimated, st2.HasRolloutContext)
		}
	})

	t.Run("turn_context_model_switch_clears_stale_context", func(t *testing.T) {
		dir := t.TempDir()
		p := filepath.Join(dir, "rollout-switch.jsonl")
		content := "" +
			`{"ordinal":1,"type":"session_meta","payload":{"id":"tid-sw"}}` + "\n" +
			`{"ordinal":2,"type":"turn_context","payload":{"turn_id":"t1","model":"gpt-5.4"}}` + "\n" +
			`{"ordinal":3,"type":"event_msg","payload":{"type":"token_count","info":{"last_token_usage":{"input_tokens":60000},"model_context_window":258400}}}` + "\n" +
			`{"ordinal":4,"type":"turn_context","payload":{"turn_id":"t2","model":"o3"}}` + "\n"
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		col := transcript.NewCollector(cache.NewFileCache(filepath.Join(dir, "cache")))
		st := &hud.CanonicalState{HostID: "codex", Model: hud.ModelInfo{ID: "o3"}, Workspace: hud.WorkspaceInfo{SessionID: "tid-sw", TranscriptPath: p}}
		if err := col.Collect(context.Background(), st); err != nil {
			t.Fatal(err)
		}
		if st.RolloutContextUsed != 0 || st.RolloutContextLimit != 0 || st.Context.Used != 0 {
			t.Fatalf("turn_context model switch must clear stale context, got rollout=(%d,%d) ctx=%+v", st.RolloutContextUsed, st.RolloutContextLimit, st.Context)
		}
	})
}

func TestTranscriptT05CursorMigrationV1V2V3ConcurrencyAndSingleFDContinuity(t *testing.T) {
	var _ port.RolloutContinuityVerifier = transcript.NewCollector(nil)

	makeRolloutFile := func(t *testing.T, dir, name, extra string) (string, []byte) {
		t.Helper()
		p := filepath.Join(dir, name)
		body := "" +
			`{"ordinal":1,"type":"session_meta","timestamp":"2026-12-14T10:00:00Z","payload":{"id":"tid-m"}}` + "\n" +
			`{"ordinal":2,"type":"turn_context","timestamp":"2026-12-14T10:00:01Z","payload":{"turn_id":"t1","model":"gpt-5.4"}}` + "\n" +
			`{"ordinal":3,"type":"event_msg","timestamp":"2026-12-14T10:00:02Z","payload":{"type":"token_count","info":{"total_token_usage":{"input_tokens":10000,"output_tokens":500,"reasoning_output_tokens":200},"last_token_usage":{"total_tokens":42000},"model_context_window":258400}}}` + "\n" +
			extra
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		return p, []byte(body)
	}

	// (a) Unchanged old v1/v2 cursor (SchemaVersion=1/2, Offset>0, SourceGen=0, PersistedSourceGen=5)
	// in BOTH CostEnabled=true and CostEnabled=false -> CostEnabled=true anchors SourceGen=5 (no recompute!),
	// CostEnabled=false -> later CostEnabled=true also calibrates to 5!
	for _, oldVer := range []int{1, 2} {
		t.Run("old_schema_v"+string(rune('0'+oldVer))+"_unchanged_anchors_to_5", func(t *testing.T) {
			dir := t.TempDir()
			p, data := makeRolloutFile(t, dir, "rollout-v12.jsonl", "")
			fc := cache.NewFileCache(filepath.Join(dir, "cache"))
			oldCur := transcript.CursorState{SchemaVersion: oldVer, SourceGen: 0, Offset: int64(len(data))}
			rawOld, _ := json.Marshal(oldCur)
			_ = fc.WriteAtomic("transcript", p, rawOld)

			// Direct CostEnabled=true -> anchors to 5.
			col := transcript.NewCollector(fc)
			st := &hud.CanonicalState{HostID: "codex", CostEnabled: true, PersistedSourceGen: 5, Workspace: hud.WorkspaceInfo{SessionID: "tid-m", TranscriptPath: p}}
			if err := col.Collect(context.Background(), st); err != nil {
				t.Fatal(err)
			}
			if st.SourceGen != 5 || st.SourceGenUnanchored {
				t.Fatalf("v%d CostEnabled=true got SourceGen=%d Unanchored=%v, want 5, false", oldVer, st.SourceGen, st.SourceGenUnanchored)
			}

			// Now test CostEnabled=false -> later CostEnabled=true calibrates to 5!
			fc2 := cache.NewFileCache(filepath.Join(dir, "cache2"))
			_ = fc2.WriteAtomic("transcript", p, rawOld)
			col2 := transcript.NewCollector(fc2)
			stOff := &hud.CanonicalState{HostID: "codex", CostEnabled: false, PersistedSourceGen: 5, Workspace: hud.WorkspaceInfo{SessionID: "tid-m", TranscriptPath: p}}
			_ = col2.Collect(context.Background(), stOff)
			if stOff.SourceGen != 1 || !stOff.SourceGenUnanchored {
				t.Fatalf("v%d CostEnabled=false got SourceGen=%d Unanchored=%v, want 1, true", oldVer, stOff.SourceGen, stOff.SourceGenUnanchored)
			}
			stOn := &hud.CanonicalState{HostID: "codex", CostEnabled: true, PersistedSourceGen: 5, Workspace: hud.WorkspaceInfo{SessionID: "tid-m", TranscriptPath: p}}
			_ = col2.Collect(context.Background(), stOn)
			if stOn.SourceGen != 5 || stOn.SourceGenUnanchored {
				t.Fatalf("v%d re-enable cost got SourceGen=%d Unanchored=%v, want 5, false", oldVer, stOn.SourceGen, stOn.SourceGenUnanchored)
			}
		})
	}

	// Helper to seed a legacy v3 cursor (TelemetryFieldsVersion=0) with valid anchors on p.
	seedLegacyV3Cursor := func(t *testing.T, fc *cache.FileCache, p string, sourceGen uint64, unanchored, sawRebuild bool) transcript.CursorState {
		t.Helper()
		tmpCol := transcript.NewCollector(cache.NewFileCache(t.TempDir()))
		cand, err := tmpCol.ScanToCandidateWithHints(context.Background(), p, "codex", "tid-m", true, 1)
		if err != nil {
			t.Fatal(err)
		}
		cur := cand.Cursor
		cur.TelemetryFieldsVersion = 0
		cur.AlignedPrefixOffset = 0
		cur.AlignedPrefixHashState = nil
		cur.FullPrefixSHA256 = ""
		cur.SourceGen = sourceGen
		cur.SourceGenUnanchored = unanchored
		cur.UnanchoredSawRebuild = sawRebuild
		rawCur, _ := json.Marshal(cur)
		if err := fc.WriteAtomic("transcript", p, rawCur); err != nil {
			t.Fatal(err)
		}
		return cur
	}

	// (b) Anchored v3 SourceGen=3 (equal offset & advancing offset -> keeps SourceGen=3, populates TelemetryFieldsVersion=1 & Reasoning=200).
	t.Run("anchored_v3_gen3_equal_and_advancing_keeps_gen3", func(t *testing.T) {
		for _, advance := range []bool{false, true} {
			dir := t.TempDir()
			p, _ := makeRolloutFile(t, dir, "rollout-g3.jsonl", "")
			fc := cache.NewFileCache(filepath.Join(dir, "cache"))
			seedLegacyV3Cursor(t, fc, p, 3, false, false)
			if advance {
				f, _ := os.OpenFile(p, os.O_APPEND|os.O_WRONLY, 0o600)
				_, _ = f.WriteString(`{"ordinal":4,"type":"event_msg","payload":{"type":"task_complete"}}` + "\n")
				_ = f.Close()
			}
			col := transcript.NewCollector(fc)
			st := &hud.CanonicalState{HostID: "codex", CostEnabled: true, PersistedSourceGen: 3, Workspace: hud.WorkspaceInfo{SessionID: "tid-m", TranscriptPath: p}}
			if err := col.Collect(context.Background(), st); err != nil {
				t.Fatal(err)
			}
			if st.SourceGen != 3 || st.SourceGenUnanchored {
				t.Fatalf("advance=%v: got SourceGen=%d Unanchored=%v, want 3, false", advance, st.SourceGen, st.SourceGenUnanchored)
			}
			if st.Tokens == nil || st.Tokens.Reasoning != 200 || st.RolloutPrefixFullSHA256 == "" {
				t.Fatalf("advance=%v: telemetry not migrated: tokens=%+v sha=%q", advance, st.Tokens, st.RolloutPrefixFullSHA256)
			}
		}
	})

	// (c) Continuous v3 SourceGen=0 (equal & advancing: CostEnabled=true Persisted=5 -> 5; CostEnabled=false -> 1 unanchored; UnanchoredSawRebuild=true -> 6).
	t.Run("continuous_v3_gen0_rules", func(t *testing.T) {
		for _, advance := range []bool{false, true} {
			// CostEnabled=true, PersistedSourceGen=5 -> 5
			dir := t.TempDir()
			p, _ := makeRolloutFile(t, dir, "rollout-g0a.jsonl", "")
			fc := cache.NewFileCache(filepath.Join(dir, "cache"))
			seedLegacyV3Cursor(t, fc, p, 0, false, false)
			if advance {
				f, _ := os.OpenFile(p, os.O_APPEND|os.O_WRONLY, 0o600)
				_, _ = f.WriteString(`{"ordinal":4,"type":"event_msg","payload":{"type":"task_complete"}}` + "\n")
				_ = f.Close()
			}
			col := transcript.NewCollector(fc)
			st := &hud.CanonicalState{HostID: "codex", CostEnabled: true, PersistedSourceGen: 5, Workspace: hud.WorkspaceInfo{SessionID: "tid-m", TranscriptPath: p}}
			_ = col.Collect(context.Background(), st)
			if st.SourceGen != 5 || st.SourceGenUnanchored {
				t.Fatalf("g0 CostEnabled=true adv=%v: got (%d, %v), want (5, false)", advance, st.SourceGen, st.SourceGenUnanchored)
			}

			// CostEnabled=false -> SourceGen=1, SourceGenUnanchored=true
			fc2 := cache.NewFileCache(filepath.Join(dir, "cache2"))
			seedLegacyV3Cursor(t, fc2, p, 0, false, false)
			col2 := transcript.NewCollector(fc2)
			stOff := &hud.CanonicalState{HostID: "codex", CostEnabled: false, PersistedSourceGen: 5, Workspace: hud.WorkspaceInfo{SessionID: "tid-m", TranscriptPath: p}}
			_ = col2.Collect(context.Background(), stOff)
			if stOff.SourceGen != 1 || !stOff.SourceGenUnanchored {
				t.Fatalf("g0 CostEnabled=false adv=%v: got (%d, %v), want (1, true)", advance, stOff.SourceGen, stOff.SourceGenUnanchored)
			}

			// UnanchoredSawRebuild=true + CostEnabled=true, Persisted=5 -> 6
			fc3 := cache.NewFileCache(filepath.Join(dir, "cache3"))
			seedLegacyV3Cursor(t, fc3, p, 0, false, true)
			col3 := transcript.NewCollector(fc3)
			stReb := &hud.CanonicalState{HostID: "codex", CostEnabled: true, PersistedSourceGen: 5, Workspace: hud.WorkspaceInfo{SessionID: "tid-m", TranscriptPath: p}}
			_ = col3.Collect(context.Background(), stReb)
			if stReb.SourceGen != 6 || stReb.SourceGenUnanchored {
				t.Fatalf("g0 SawRebuild=true adv=%v: got (%d, %v), want (6, false)", advance, stReb.SourceGen, stReb.SourceGenUnanchored)
			}
		}
	})

	// (d) Broken-continuity zero-gen v3 cursor (SchemaVersion=3, SourceGen=0, SourceGenUnanchored=false, Offset>0)
	// replaced while !CostEnabled -> SourceGen=1, SourceGenUnanchored=true, UnanchoredSawRebuild=true;
	// later CostEnabled=true (PersistedSourceGen=5) -> calibrates to 6 > 5!
	t.Run("broken_continuity_gen0_v3_off_cost_then_reenable_calibrates_to_6", func(t *testing.T) {
		dir := t.TempDir()
		p, _ := makeRolloutFile(t, dir, "rollout-brk.jsonl", "")
		fc := cache.NewFileCache(filepath.Join(dir, "cache"))
		seedLegacyV3Cursor(t, fc, p, 0, false, false)

		// Replace file completely with different content!
		replaced := `{"ordinal":1,"type":"session_meta","payload":{"id":"tid-m"}}` + "\n" +
			`{"ordinal":2,"type":"turn_context","payload":{"turn_id":"t-new","model":"gpt-5.4"}}` + "\n"
		if err := os.WriteFile(p, []byte(replaced), 0o600); err != nil {
			t.Fatal(err)
		}

		col := transcript.NewCollector(fc)
		stOff := &hud.CanonicalState{HostID: "codex", CostEnabled: false, PersistedSourceGen: 5, Workspace: hud.WorkspaceInfo{SessionID: "tid-m", TranscriptPath: p}}
		if err := col.Collect(context.Background(), stOff); err != nil {
			t.Fatal(err)
		}
		if stOff.SourceGen != 1 || !stOff.SourceGenUnanchored {
			t.Fatalf("broken gen0 off-cost got (%d, %v), want (1, true)", stOff.SourceGen, stOff.SourceGenUnanchored)
		}
		cur, ok := col.LoadCachedCursor(p)
		if !ok || !cur.UnanchoredSawRebuild {
			t.Fatalf("expected UnanchoredSawRebuild=true on broken gen0 v3 off-cost replacement, got %+v", cur)
		}

		// Re-enable cost with PersistedSourceGen=5 -> MUST calibrate to 6 > 5!
		stOn := &hud.CanonicalState{HostID: "codex", CostEnabled: true, PersistedSourceGen: 5, Workspace: hud.WorkspaceInfo{SessionID: "tid-m", TranscriptPath: p}}
		if err := col.Collect(context.Background(), stOn); err != nil {
			t.Fatal(err)
		}
		if stOn.SourceGen != 6 || stOn.SourceGenUnanchored {
			t.Fatalf("re-enable after broken gen0 v3 replacement got (%d, %v), want (6, false)", stOn.SourceGen, stOn.SourceGenUnanchored)
		}
	})

	// (e) Equal-offset concurrent migration race (CostEnabled=true vs CostEnabled=false):
	// staged PrepareRender candidate MUST return port.ErrStagedCommitConflict when incompatible !CostEnabled winner lands first!
	t.Run("equal_offset_concurrent_migration_race_staged_conflict_and_direct_rescan", func(t *testing.T) {
		dir := t.TempDir()
		p, _ := makeRolloutFile(t, dir, "rollout-race.jsonl", "")
		fc := cache.NewFileCache(filepath.Join(dir, "cache"))
		seedLegacyV3Cursor(t, fc, p, 0, false, false)

		// CostEnabled=true prepares staged candidate expecting SourceGen=5, SourceGenUnanchored=false.
		staging := cache.NewStagingCacheStore(fc)
		baseCol := transcript.NewCollector(fc)
		stagedCol := baseCol.WithCache(staging)
		candOn, err := stagedCol.ScanToCandidateWithHints(context.Background(), p, "codex", "tid-m", true, 5)
		if err != nil {
			t.Fatal(err)
		}
		if candOn.Kind != transcript.CandidateTelemetryMigration {
			t.Fatalf("candOn.Kind = %q, want %q", candOn.Kind, transcript.CandidateTelemetryMigration)
		}
		if _, ok, err := stagedCol.CommitCandidate(p, candOn); err != nil || !ok {
			t.Fatalf("stage CommitCandidate failed: ok=%v err=%v", ok, err)
		}

		// Concurrent !CostEnabled writer wins on disk first (writes TelemetryFieldsVersion=1, SourceGen=1, SourceGenUnanchored=true).
		stOff := &hud.CanonicalState{HostID: "codex", CostEnabled: false, PersistedSourceGen: 5, Workspace: hud.WorkspaceInfo{SessionID: "tid-m", TranscriptPath: p}}
		if err := baseCol.Collect(context.Background(), stOff); err != nil {
			t.Fatal(err)
		}

		// Staged Commit MUST fail with port.ErrStagedCommitConflict because winner is incompatible!
		cErr := staging.Commit(context.Background())
		if !errors.Is(cErr, port.ErrStagedCommitConflict) {
			t.Fatalf("expected port.ErrStagedCommitConflict on incompatible migration winner, got %v", cErr)
		}

		// Direct Collect with CostEnabled=true rescans and calibrates cleanly to SourceGen=5!
		stOn := &hud.CanonicalState{HostID: "codex", CostEnabled: true, PersistedSourceGen: 5, Workspace: hud.WorkspaceInfo{SessionID: "tid-m", TranscriptPath: p}}
		if err := baseCol.Collect(context.Background(), stOn); err != nil {
			t.Fatal(err)
		}
		if stOn.SourceGen != 5 || stOn.SourceGenUnanchored {
			t.Fatalf("direct rescan after incompatible winner got (%d, %v), want (5, false)", stOn.SourceGen, stOn.SourceGenUnanchored)
		}
	})

	// (f) Single-FD CollectWithContinuityCheck: rejects mid-file 50 KiB tamper, eliminates post-open path swap TOCTOU, accepts genuine append.
	t.Run("single_fd_continuity_check_mid_tamper_toctou_and_append", func(t *testing.T) {
		dir := t.TempDir()
		p := filepath.Join(dir, "rollout-cont.jsonl")
		var b bytes.Buffer
		b.WriteString(`{"ordinal":1,"type":"session_meta","payload":{"id":"tid-c"}}` + "\n")
		b.WriteString(`{"ordinal":2,"type":"turn_context","payload":{"turn_id":"t1","model":"gpt-5.4"}}` + "\n")
		padLine := `{"ordinal":3,"type":"event_msg","payload":{"type":"note","output":"` + strings.Repeat("A", 1000) + `"}}` + "\n"
		for b.Len() < 102400 {
			b.WriteString(padLine)
		}
		orig := append([]byte(nil), b.Bytes()...)
		origOffset := int64(len(orig))
		origSHA := sha256.Sum256(orig)
		origSHAHex := hex.EncodeToString(origSHA[:])
		appended := append(append([]byte(nil), orig...), []byte(`{"ordinal":999,"type":"event_msg","payload":{"type":"token_count","info":{"last_token_usage":{"input_tokens":55000}}}}`+"\n")...)

		// 1. Mid-file 50 KiB tamper preserving [0..4096) and [origOffset-256..origOffset) MUST be rejected!
		tampered := append([]byte(nil), appended...)
		tampered[50*1024] ^= 0x01
		if err := os.WriteFile(p, tampered, 0o600); err != nil {
			t.Fatal(err)
		}
		col := transcript.NewCollector(cache.NewReadOnlyCacheStore(cache.NewFileCache(filepath.Join(dir, "cache"))))
		stTamper := &hud.CanonicalState{HostID: "codex", Workspace: hud.WorkspaceInfo{SessionID: "tid-c", TranscriptPath: p}}
		_, verified, err := col.CollectWithContinuityCheck(context.Background(), stTamper, port.RolloutContinuityCheck{
			ExpectedOffset:        origOffset,
			ExpectedFullPrefixSHA: origSHAHex,
		})
		if err != nil {
			t.Fatalf("tamper check err: %v", err)
		}
		if verified || stTamper.RolloutContextUsed != 0 {
			t.Fatalf("mid-file 50 KiB tamper MUST be rejected: verified=%v used=%d", verified, stTamper.RolloutContextUsed)
		}

		// 2. Genuine append with post-open path swap hook: because verification and reading share ONE FD,
		// swapping the file at path after open cannot mix verified prefix with attacker's replacement lines!
		if err := os.WriteFile(p, appended, 0o600); err != nil {
			t.Fatal(err)
		}
		swappedCol := transcript.NewCollector(
			cache.NewReadOnlyCacheStore(cache.NewFileCache(filepath.Join(dir, "cache"))),
			transcript.WithContinuityCheckAfterOpenHook(func(target string) {
				attacker := append(append([]byte(nil), orig...), []byte(`{"ordinal":999,"type":"event_msg","payload":{"type":"token_count","info":{"last_token_usage":{"input_tokens":999999}}}}`+"\n")...)
				tmpSwap := target + ".evil"
				_ = os.WriteFile(tmpSwap, attacker, 0o600)
				_ = os.Rename(tmpSwap, target)
			}),
		)
		stGood := &hud.CanonicalState{HostID: "codex", Workspace: hud.WorkspaceInfo{SessionID: "tid-c", TranscriptPath: p}}
		_, verified, err = swappedCol.CollectWithContinuityCheck(context.Background(), stGood, port.RolloutContinuityCheck{
			ExpectedOffset:        origOffset,
			ExpectedFullPrefixSHA: origSHAHex,
		})
		if err != nil {
			t.Fatalf("genuine append check err: %v", err)
		}
		if !verified || stGood.RolloutContextUsed != 55_000 || stGood.RolloutContextEstimated {
			t.Fatalf("single-FD check must read genuine 55000 (not swapped 999999): verified=%v used=%d est=%v", verified, stGood.RolloutContextUsed, stGood.RolloutContextEstimated)
		}
	})

	// (g) Corrupted AlignedPrefixHashState on an existing TelemetryFieldsVersion==1 cursor MUST recover cleanly on append!
	t.Run("corrupted_aligned_hash_on_v1_cursor_recovers_on_append", func(t *testing.T) {
		dir := t.TempDir()
		p, data1 := makeRolloutFile(t, dir, "rollout-corrupt-hash.jsonl", "")
		fc := cache.NewFileCache(filepath.Join(dir, "cache"))
		col := transcript.NewCollector(fc)

		st1 := &hud.CanonicalState{HostID: "codex", CostEnabled: true, PersistedSourceGen: 3, Workspace: hud.WorkspaceInfo{SessionID: "tid-m", TranscriptPath: p}}
		if err := col.Collect(context.Background(), st1); err != nil {
			t.Fatal(err)
		}
		// Corrupt the persisted v1 cursor's AlignedPrefixHashState while keeping TelemetryFieldsVersion==1 & Offset intact.
		rawCur, _, hit := fc.Read("transcript", p)
		if !hit {
			t.Fatal("missing initial cursor")
		}
		var cur transcript.CursorState
		if err := json.Unmarshal(rawCur, &cur); err != nil {
			t.Fatal(err)
		}
		if cur.TelemetryFieldsVersion < 1 {
			t.Fatalf("expected TelemetryFieldsVersion>=1, got %d", cur.TelemetryFieldsVersion)
		}
		cur.AlignedPrefixHashState = make([]byte, 108)
		cur.AlignedPrefixHashState[40] = 0xAB // corrupt residual byte
		badRaw, _ := json.Marshal(cur)
		if err := fc.WriteAtomic("transcript", p, badRaw); err != nil {
			t.Fatal(err)
		}

		// Append a new rollout line and verify Collect recovers cleanly, advances Offset, and restores valid SHA-256!
		extraLine := `{"ordinal":4,"type":"event_msg","timestamp":"2026-12-14T10:00:05Z","payload":{"type":"token_count","info":{"last_token_usage":{"input_tokens":77000},"model_context_window":258400}}}` + "\n"
		data2 := append(append([]byte(nil), data1...), []byte(extraLine)...)
		if err := os.WriteFile(p, data2, 0o600); err != nil {
			t.Fatal(err)
		}

		st2 := &hud.CanonicalState{HostID: "codex", CostEnabled: true, PersistedSourceGen: 3, Workspace: hud.WorkspaceInfo{SessionID: "tid-m", TranscriptPath: p}}
		if err := col.Collect(context.Background(), st2); err != nil {
			t.Fatal(err)
		}
		wantSHA := sha256.Sum256(data2)
		if st2.RolloutPrefixFullSHA256 != hex.EncodeToString(wantSHA[:]) {
			t.Fatalf("repaired RolloutPrefixFullSHA256 = %q, want %x", st2.RolloutPrefixFullSHA256, wantSHA)
		}
		if st2.RolloutContextUsed != 77_000 {
			t.Fatalf("expected repaired RolloutContextUsed=77000, got %d", st2.RolloutContextUsed)
		}
		rawAfter, _, hitAfter := fc.Read("transcript", p)
		if !hitAfter {
			t.Fatal("missing repaired cursor")
		}
		var curAfter transcript.CursorState
		if err := json.Unmarshal(rawAfter, &curAfter); err != nil {
			t.Fatal(err)
		}
		if curAfter.Offset != int64(len(data2)) || curAfter.AlignedPrefixHashState[40] != 0 {
			t.Fatalf("cursor was NOT repaired on disk! offset=%d (want %d) byte[40]=0x%02x", curAfter.Offset, len(data2), curAfter.AlignedPrefixHashState[40])
		}
	})
}
