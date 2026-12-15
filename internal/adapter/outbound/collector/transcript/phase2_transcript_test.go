package transcript_test

import (
	"context"
	"crypto/sha256"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/collector/transcript"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/cache"
	"github.com/FlameMida/agent-hud/internal/domain/hud"
)

func padJSONLineToSize(prefixJSON string, targetLen int) string {
	// Include a deterministic per-line digest at the end of the JSON line so distinct lines
	// have realistic distinct content within the final 256-byte tail window.
	sum := sha256.Sum256([]byte(prefixJSON))
	suffix := fmt.Sprintf(`","t":"%x"}`+"\n", sum[:8])
	padLen := targetLen - len(prefixJSON) - len(suffix)
	if padLen < 0 {
		padLen = 0
	}
	return prefixJSON + strings.Repeat("x", padLen) + suffix
}

func TestTranscriptV3BoundedScanRejectsMidScanShrinkAndStaleIncrementalCandidates(t *testing.T) {
	t.Run("Case1_NormalIncrementalKeepsSourceGen1", func(t *testing.T) {
		dir := t.TempDir()
		txPath := filepath.Join(dir, "tx.jsonl")
		line1 := padJSONLineToSize(`{"step_index":1,"type":"PLANNER_RESPONSE","model":"gemini-2.5-pro","input_tokens":500,"output_tokens":100,"pad":"`, 1000)
		line2 := padJSONLineToSize(`{"step_index":2,"type":"PLANNER_RESPONSE","model":"gemini-2.5-pro","input_tokens":500,"output_tokens":100,"pad":"`, 1000)
		if err := os.WriteFile(txPath, []byte(line1), 0o600); err != nil {
			t.Fatal(err)
		}

		fc := cache.NewFileCache(t.TempDir())
		col := transcript.NewCollector(fc)
		cand1, err := col.ScanToCandidate(context.Background(), txPath, "agy", "")
		if err != nil {
			t.Fatal(err)
		}
		cur1, ok1, err := col.CommitCandidate(txPath, cand1)
		if err != nil || !ok1 || cur1.SourceGen != 1 || cur1.Offset != 1000 {
			t.Fatalf("initial commit: ok=%v err=%v cur=(gen=%d off=%d)", ok1, err, cur1.SourceGen, cur1.Offset)
		}

		// Grow 1000B -> 2000B
		if err := os.WriteFile(txPath, []byte(line1+line2), 0o600); err != nil {
			t.Fatal(err)
		}
		cand2, err := col.ScanToCandidate(context.Background(), txPath, "agy", "")
		if err != nil {
			t.Fatal(err)
		}
		if cand2.Kind != transcript.CandidateIncremental {
			t.Fatalf("expected incremental candidate, got %q", cand2.Kind)
		}
		cur2, ok2, err := col.CommitCandidate(txPath, cand2)
		if err != nil || !ok2 || cur2.SourceGen != 1 || cur2.Offset != 2000 {
			t.Fatalf("incremental commit: ok=%v err=%v cur=(gen=%d off=%d)", ok2, err, cur2.SourceGen, cur2.Offset)
		}
	})

	t.Run("Case2_MidScanShrinkFrom102400To81920AbandonsMixedScanAndDetectsExact6560TokensAndBYOM", func(t *testing.T) {
		dir := t.TempDir()
		txPath := filepath.Join(dir, "agy.jsonl")

		// Seed initial 8192B (8 lines x 1024B each, input=400, output=10 per line) -> disk=8192B, SourceGen=1.
		var initBuf strings.Builder
		for i := 0; i < 8; i++ {
			initBuf.WriteString(padJSONLineToSize(fmt.Sprintf(`{"step_index":%d,"type":"PLANNER_RESPONSE","model":"gemini-2.5-pro","input_tokens":400,"output_tokens":10,"pad":"`, i), 1024))
		}
		if err := os.WriteFile(txPath, []byte(initBuf.String()), 0o600); err != nil {
			t.Fatal(err)
		}

		fc := cache.NewFileCache(t.TempDir())
		seedCol := transcript.NewCollector(fc)
		c0, err := seedCol.ScanToCandidate(context.Background(), txPath, "agy", "")
		if err != nil {
			t.Fatal(err)
		}
		cur0, ok0, err := seedCol.CommitCandidate(txPath, c0)
		if err != nil || !ok0 || cur0.Offset != 8192 || cur0.SourceGen != 1 {
			t.Fatalf("seed 8192B failed: ok=%v err=%v off=%d gen=%d", ok0, err, cur0.Offset, cur0.SourceGen)
		}

		// File grows to 102400B (100 lines x 1024B).
		var bigBuf strings.Builder
		bigBuf.WriteString(initBuf.String())
		for i := 8; i < 100; i++ {
			bigBuf.WriteString(padJSONLineToSize(fmt.Sprintf(`{"step_index":%d,"type":"PLANNER_RESPONSE","model":"gemini-2.5-pro","input_tokens":100,"output_tokens":10,"pad":"`, i), 1024))
		}
		if err := os.WriteFile(txPath, []byte(bigBuf.String()), 0o600); err != nil {
			t.Fatal(err)
		}

		// Construct the rewritten 81920B file (80 lines x 1024B, exact total tokens = 80 * (80+2) = 6560, line index 8 = 9th line has MODEL_ALPHA_BYOM!).
		var shrunkBuf strings.Builder
		for i := 0; i < 80; i++ {
			model := "gemini-2.5-pro"
			if i == 8 { // 9th line (1-based) contains MODEL_ALPHA_BYOM
				model = "MODEL_ALPHA_BYOM"
			}
			shrunkBuf.WriteString(padJSONLineToSize(fmt.Sprintf(`{"step_index":%d,"type":"PLANNER_RESPONSE","model":%q,"input_tokens":80,"output_tokens":2,"pad":"`, i, model), 1024))
		}
		shrunkBytes := []byte(shrunkBuf.String())
		if len(shrunkBytes) != 81920 {
			t.Fatalf("test setup: shrunk size=%d, want 81920", len(shrunkBytes))
		}

		// Hook shrinks & rewrites file in-place (preserving inode!) after probe reads first 64 KiB!
		rewritten := false
		col := transcript.NewCollector(fc, transcript.WithMidScanHook(func(bytesRead int64) {
			if !rewritten && bytesRead >= 64*1024 {
				rewritten = true
				f, oErr := os.OpenFile(txPath, os.O_WRONLY|os.O_TRUNC, 0o600)
				if oErr == nil {
					_, _ = f.Write(shrunkBytes)
					_ = f.Close()
				}
			}
		}))

		st := &hud.CanonicalState{
			HostID:    "agy",
			Workspace: hud.WorkspaceInfo{TranscriptPath: txPath},
		}
		if err := col.Collect(context.Background(), st); err != nil {
			t.Fatalf("Collect after mid-scan shrink failed: %v", err)
		}
		if !rewritten {
			t.Fatalf("mid-scan hook did not fire")
		}
		if st.Tokens == nil || st.Tokens.Total != 6560 {
			t.Fatalf("Tokens.Total = %+v, want exact 6560 (mixed scan was not abandoned!)", st.Tokens)
		}
		if st.BillingMode != "api" {
			t.Fatalf("failed to detect MODEL_ALPHA_BYOM on 9th line after mid-scan shrink rewrite! BillingMode=%q", st.BillingMode)
		}

		// Verify persisted cursor bumped SourceGen to 2 and recorded SawBYOM=true.
		curAfter, ok := col.LoadCachedCursor(txPath)
		if !ok || curAfter.SourceGen != 2 || !curAfter.SawBYOM || curAfter.Offset != 81920 {
			t.Fatalf("unexpected cursor after mid-scan rebuild: ok=%v gen=%d sawBYOM=%v off=%d", ok, curAfter.SourceGen, curAfter.SawBYOM, curAfter.Offset)
		}
	})

	t.Run("Case3_And_Case4_StaleIncrementalRejectedByBaseTailAndProbeTailAnchors", func(t *testing.T) {
		dir := t.TempDir()
		txPath := filepath.Join(dir, "stale.jsonl")
		makeLines := func(prefixChar string, count int) string {
			var b strings.Builder
			for i := 0; i < count; i++ {
				b.WriteString(padJSONLineToSize(fmt.Sprintf(`{"step_index":%d,"type":"PLANNER_RESPONSE","model":"gemini-2.5-pro","input_tokens":10,"output_tokens":5,"tag":"%s-%d","pad":"`, i, prefixChar, i), 1000))
			}
			return b.String()
		}

		// Seed disk=6000B.
		orig6k := makeLines("A", 6)
		if err := os.WriteFile(txPath, []byte(orig6k), 0o600); err != nil {
			t.Fatal(err)
		}
		fc := cache.NewFileCache(t.TempDir())
		col := transcript.NewCollector(fc)
		cSeed, _ := col.ScanToCandidate(context.Background(), txPath, "agy", "")
		_, ok, _ := col.CommitCandidate(txPath, cSeed)
		if !ok {
			t.Fatal("seed commit failed")
		}

		// Case 3: File grows to 9000B, P scans incremental 6000->9000 and pauses.
		orig9k := orig6k + makeLines("B", 3)
		_ = os.WriteFile(txPath, []byte(orig9k), 0o600)
		candP, err := col.ScanToCandidate(context.Background(), txPath, "agy", "")
		if err != nil || candP.Kind != transcript.CandidateIncremental {
			t.Fatalf("candP setup: kind=%q err=%v", candP.Kind, err)
		}

		// Meanwhile Q advances file + disk cursor to 12000B, then file truncates to 5000B and re-appends DIFFERENT content to 9000B.
		_ = os.WriteFile(txPath, []byte(orig9k+makeLines("C", 3)), 0o600)
		candQ, errQ := col.ScanToCandidate(context.Background(), txPath, "agy", "")
		if errQ != nil {
			t.Fatal(errQ)
		}
		if _, okQ, errQC := col.CommitCandidate(txPath, candQ); errQC != nil || !okQ {
			t.Fatalf("Q commit to 12000B failed: ok=%v err=%v", okQ, errQC)
		}
		rewritten9k := makeLines("A", 5) + makeLines("Z", 4)
		f, _ := os.OpenFile(txPath, os.O_WRONLY|os.O_TRUNC, 0o600)
		_, _ = f.WriteString(rewritten9k)
		_ = f.Close()

		// P attempts commit -> MUST be rejected by baseTailAnchor & disk anchor checks!
		_, committed, err := col.CommitCandidate(txPath, candP)
		if err != nil {
			t.Fatal(err)
		}
		if committed {
			t.Fatalf("stale incremental candidate P should have been rejected after truncate+reappend!")
		}

		// Case 4: Fresh seed at 6000B, grow to 12000B, P scans to 12000B, then bytes [6000,12000) rewritten in-place to same 12000B!
		dir4 := t.TempDir()
		tx4 := filepath.Join(dir4, "same_len_rewrite.jsonl")
		fc4 := cache.NewFileCache(t.TempDir())
		col4 := transcript.NewCollector(fc4)
		_ = os.WriteFile(tx4, []byte(orig6k), 0o600)
		c4Seed, _ := col4.ScanToCandidate(context.Background(), tx4, "agy", "")
		_, _, _ = col4.CommitCandidate(tx4, c4Seed)

		_ = os.WriteFile(tx4, []byte(orig6k+makeLines("B", 6)), 0o600)
		cand4P, _ := col4.ScanToCandidate(context.Background(), tx4, "agy", "")
		// Rewrite second half with different tail bytes, exact same 12000B length.
		f4, _ := os.OpenFile(tx4, os.O_WRONLY|os.O_TRUNC, 0o600)
		_, _ = f4.WriteString(orig6k + makeLines("Y", 6))
		_ = f4.Close()

		_, committed4, _ := col4.CommitCandidate(tx4, cand4P)
		if committed4 {
			t.Fatalf("candidate P4 should have been rejected by probeTailAnchor/scanEndTailAnchor!")
		}
	})

	t.Run("Case5_TranscriptCompleteFalseWhenDiskHasUnscannedCompleteLine", func(t *testing.T) {
		dir := t.TempDir()
		txPath := filepath.Join(dir, "partial.jsonl")
		line1 := `{"step_index":1,"type":"PLANNER_RESPONSE","model":"gemini-2.5-pro","input_tokens":100,"output_tokens":20}` + "\n"
		_ = os.WriteFile(txPath, []byte(line1), 0o600)

		fc := cache.NewFileCache(t.TempDir())
		col := transcript.NewCollector(fc)
		cand, err := col.ScanToCandidate(context.Background(), txPath, "agy", "")
		if err != nil || !cand.TranscriptComplete {
			t.Fatalf("expected TranscriptComplete=true initially: err=%v complete=%v", err, cand.TranscriptComplete)
		}

		// Append another complete line on disk AFTER cand was scanned.
		line2 := `{"step_index":2,"type":"PLANNER_RESPONSE","model":"MODEL_ALPHA_BYOM","input_tokens":100,"output_tokens":20}` + "\n"
		_ = os.WriteFile(txPath, []byte(line1+line2), 0o600)

		// VerifyTranscriptComplete checks live disk last complete line offset > cand.ProbeOffset -> false!
		if col.IsCandidateCoveringLiveCompleteLines(txPath, cand.ProbeOffset) {
			t.Fatalf("expected false when disk has unscanned complete line past ProbeOffset")
		}
	})
}

func TestTranscriptV3ClaudeAliasBridgingAndCodexUnionDiffAndFullEqualsIncremental(t *testing.T) {
	now := time.Date(2026, 12, 14, 10, 1, 0, 0, time.UTC)

	t.Run("Claude alias bridging zero double-count, estimated TTFT, and full == incremental", func(t *testing.T) {
		rawFixture, err := os.ReadFile(filepath.Join("testdata", "claude_blocks.jsonl"))
		if err != nil {
			t.Fatal(err)
		}
		lines := strings.Split(strings.TrimSpace(string(rawFixture)), "\n")

		// Full scan
		dirFull := t.TempDir()
		pathFull := filepath.Join(dirFull, "claude.jsonl")
		_ = os.WriteFile(pathFull, rawFixture, 0o600)
		colFull := transcript.NewCollector(cache.NewFileCache(t.TempDir()), transcript.WithNowFn(func() time.Time { return now }))
		stFull := &hud.CanonicalState{HostID: "claude", Workspace: hud.WorkspaceInfo{TranscriptPath: pathFull}}
		if err := colFull.Collect(context.Background(), stFull); err != nil {
			t.Fatal(err)
		}

		// Line-by-line incremental scan
		dirInc := t.TempDir()
		pathInc := filepath.Join(dirInc, "claude.jsonl")
		colInc := transcript.NewCollector(cache.NewFileCache(t.TempDir()), transcript.WithNowFn(func() time.Time { return now }))
		var acc strings.Builder
		var stInc *hud.CanonicalState
		for _, ln := range lines {
			acc.WriteString(ln)
			acc.WriteByte('\n')
			_ = os.WriteFile(pathInc, []byte(acc.String()), 0o600)
			stInc = &hud.CanonicalState{HostID: "claude", Workspace: hud.WorkspaceInfo{TranscriptPath: pathInc}}
			if err := colInc.Collect(context.Background(), stInc); err != nil {
				t.Fatal(err)
			}
		}

		// Verify alias bridging: output=750 (NOT 200+750=950!), input=1000 (NOT 2000!).
		uFull := stFull.ModelUsage["claude-sonnet-4-5"].Normal
		if uFull.UncachedInput != 1000 || uFull.Output != 750 || uFull.CacheRead != 500 || uFull.CacheWrite5m != 100 {
			t.Fatalf("Claude ModelUsage double-counted or wrong: %+v", uFull)
		}
		// Back-computed TTFT: 14000 - 2500 - 10000 = 1500ms, estimated!
		// Effective gen duration: 19000 - 11500 = 7500ms -> 750 * 1000 / 7500 = 100 tok/s!
		if stFull.Speed == nil {
			t.Fatalf("expected non-nil Claude SpeedInfo")
		}
		if stFull.Speed.SampleCount != 1 {
			t.Fatalf("SampleCount = %d, want 1 (alias merged)", stFull.Speed.SampleCount)
		}
		if stFull.Speed.TTFTMs != 1500 || stFull.Speed.TTFTProvenance != hud.SpeedProvenanceEstimated {
			t.Fatalf("Claude TTFT = (%dms, %s), want (1500ms, estimated)", stFull.Speed.TTFTMs, stFull.Speed.TTFTProvenance)
		}
		if math.Abs(stFull.Speed.CurrentTokSec-100.0) > 1e-6 {
			t.Fatalf("Claude CurrentTokSec = %v, want 100.0", stFull.Speed.CurrentTokSec)
		}

		// Full == Incremental 100% parity!
		uInc := stInc.ModelUsage["claude-sonnet-4-5"].Normal
		if uInc != uFull {
			t.Fatalf("Claude incremental ModelUsage %+v != full %+v", uInc, uFull)
		}
		if stInc.Speed == nil || stInc.Speed.SampleCount != stFull.Speed.SampleCount ||
			stInc.Speed.TTFTMs != stFull.Speed.TTFTMs ||
			math.Abs(stInc.Speed.CurrentTokSec-stFull.Speed.CurrentTokSec) > 1e-6 {
			t.Fatalf("Claude incremental Speed %+v != full %+v", stInc.Speed, stFull.Speed)
		}
	})

	t.Run("Codex ordinal filter, dual-order usage equivalence, Union(gen)\\Union(tool), and full == incremental", func(t *testing.T) {
		rawFixture, err := os.ReadFile(filepath.Join("testdata", "codex_rollout_hybrid.jsonl"))
		if err != nil {
			t.Fatal(err)
		}
		lines := strings.Split(strings.TrimSpace(string(rawFixture)), "\n")

		// Also construct reversed usage order (swap lines 10 and 11: token_usage_record BEFORE token_count).
		swappedLines := append([]string(nil), lines...)
		swappedLines[10], swappedLines[11] = swappedLines[11], swappedLines[10]

		runScan := func(srcLines []string, incremental bool) *hud.CanonicalState {
			dir := t.TempDir()
			p := filepath.Join(dir, "rollout-tid-hybrid-1.jsonl")
			col := transcript.NewCollector(cache.NewFileCache(t.TempDir()), transcript.WithNowFn(func() time.Time { return now }))
			if !incremental {
				_ = os.WriteFile(p, []byte(strings.Join(srcLines, "\n")+"\n"), 0o600)
				st := &hud.CanonicalState{HostID: "codex", Workspace: hud.WorkspaceInfo{SessionID: "tid-hybrid-1", TranscriptPath: p}}
				if err := col.Collect(context.Background(), st); err != nil {
					t.Fatal(err)
				}
				return st
			}
			var acc strings.Builder
			var st *hud.CanonicalState
			for _, ln := range srcLines {
				acc.WriteString(ln)
				acc.WriteByte('\n')
				_ = os.WriteFile(p, []byte(acc.String()), 0o600)
				st = &hud.CanonicalState{HostID: "codex", Workspace: hud.WorkspaceInfo{SessionID: "tid-hybrid-1", TranscriptPath: p}}
				if err := col.Collect(context.Background(), st); err != nil {
					t.Fatal(err)
				}
			}
			return st
		}

		stFull := runScan(lines, false)
		stInc := runScan(lines, true)
		stSwapped := runScan(swappedLines, false)

		// Copied history ordinal=2 (99999) MUST be skipped; cached_input=4000 deducted from 10000 -> uncached=6000; output=500 (NOT 500+200=700!).
		u := stFull.ModelUsage["gpt-5.4"].Normal
		if u.UncachedInput != 6000 || u.CacheRead != 4000 || u.Output != 500 {
			t.Fatalf("Codex ModelUsage wrong: %+v, want UncachedInput=6000 CacheRead=4000 Output=500", u)
		}
		// Union(gen) = [10s, 25s] = 15s; Union(2 parallel 10s tools) = [12s, 22s] = 10s; diff = 5s -> 500 / 5s = 100 tok/s!
		if stFull.Speed == nil || stFull.Speed.SampleCount != 1 || math.Abs(stFull.Speed.CurrentTokSec-100.0) > 1e-6 {
			t.Fatalf("Codex Union(gen)\\Union(tool) speed wrong: %+v, want 100 tok/s", stFull.Speed)
		}

		// Both usage orders AND incremental scan MUST match 100%!
		if stInc.ModelUsage["gpt-5.4"].Normal != u || stSwapped.ModelUsage["gpt-5.4"].Normal != u {
			t.Fatalf("Codex parity mismatch: full=%+v inc=%+v swapped=%+v", u, stInc.ModelUsage["gpt-5.4"].Normal, stSwapped.ModelUsage["gpt-5.4"].Normal)
		}
		if stInc.Speed == nil || math.Abs(stInc.Speed.CurrentTokSec-stFull.Speed.CurrentTokSec) > 1e-6 ||
			stSwapped.Speed == nil || math.Abs(stSwapped.Speed.CurrentTokSec-stFull.Speed.CurrentTokSec) > 1e-6 {
			t.Fatalf("Codex speed parity mismatch: full=%+v inc=%+v swapped=%+v", stFull.Speed, stInc.Speed, stSwapped.Speed)
		}
	})

	t.Run("Agy PLANNER_RESPONSE step_index, 10-dim ModelUsage, and WithCache(ReadOnly) zero disk write", func(t *testing.T) {
		rawSteps, err := os.ReadFile(filepath.Join("testdata", "agy_planner_steps.jsonl"))
		if err != nil {
			t.Fatal(err)
		}
		dir := t.TempDir()
		txPath := filepath.Join(dir, "agy_steps.jsonl")
		if err := os.WriteFile(txPath, rawSteps, 0o600); err != nil {
			t.Fatal(err)
		}

		fc := cache.NewFileCache(t.TempDir())
		roCache := cache.NewReadOnlyCacheStore(fc)
		col := transcript.NewCollector(fc)

		// Read-only view MUST populate ModelUsage and TranscriptComplete without writing cursor to fc.
		stRO := &hud.CanonicalState{HostID: "agy", Workspace: hud.WorkspaceInfo{TranscriptPath: txPath}}
		if err := col.WithCache(roCache).Collect(context.Background(), stRO); err != nil {
			t.Fatal(err)
		}
		if _, exists := col.LoadCachedCursor(txPath); exists {
			t.Fatalf("WithCache(ReadOnlyCacheStore) unexpectedly wrote cursor to backing FileCache")
		}
		if !stRO.TranscriptComplete {
			t.Fatalf("expected TranscriptComplete=true")
		}
		u := stRO.ModelUsage["gemini-2.5-pro"].Normal
		if u.UncachedInput != 3000 || u.Output != 750 || u.CacheRead != 1200 || u.CacheWrite5m != 100 {
			t.Fatalf("Agy ModelUsage = %+v, want Uncached=3000 Output=750 CacheRead=1200 CacheWrite5m=100", u)
		}

		// Writable collect persists v3 cursor with step_index entries (0 and 2).
		stW := &hud.CanonicalState{HostID: "agy", Workspace: hud.WorkspaceInfo{TranscriptPath: txPath}}
		if err := col.Collect(context.Background(), stW); err != nil {
			t.Fatal(err)
		}
		cur, ok := col.LoadCachedCursor(txPath)
		if !ok || len(cur.AgyStepResponses) != 2 || !cur.AgyStepResponses[0].HasStepIndex || cur.AgyStepResponses[0].StepIndex != 0 || cur.AgyStepResponses[1].StepIndex != 2 {
			t.Fatalf("unexpected AgyStepResponses: ok=%v resps=%+v", ok, cur.AgyStepResponses)
		}
	})
}
