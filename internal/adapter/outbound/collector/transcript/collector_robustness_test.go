package transcript_test

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/collector/transcript"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/cache"
	"github.com/FlameMida/agent-hud/internal/domain/hud"
)

// The transcript is written by the host CLI and is untrusted input on the render hot
// path. Collect must degrade silently on every malformed shape below: it never
// returns an error, never panics, and never blocks the statusline.

func newTestCollector(t *testing.T) (*transcript.Collector, *cache.FileCache) {
	t.Helper()
	fc := cache.NewFileCache(t.TempDir())
	return transcript.NewCollector(fc), fc
}

func collect(t *testing.T, col *transcript.Collector, path string) *hud.CanonicalState {
	t.Helper()
	state := &hud.CanonicalState{HostID: "claude", Workspace: hud.WorkspaceInfo{TranscriptPath: path}}
	if err := col.Collect(context.Background(), state); err != nil {
		t.Fatalf("Collect(%q) returned error: %v", path, err)
	}
	return state
}

func writeTranscript(t *testing.T, lines ...string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "transcript.jsonl")
	if err := os.WriteFile(path, []byte(strings.Join(lines, "")), 0o600); err != nil {
		t.Fatalf("write transcript: %v", err)
	}
	return path
}

func TestCollectDegradesModuleOnUnusablePaths(t *testing.T) {
	col, _ := newTestCollector(t)
	tmp := t.TempDir()
	dirAsPath := filepath.Join(tmp, "a-directory")
	if err := os.Mkdir(dirAsPath, 0o755); err != nil {
		t.Fatal(err)
	}

	for name, path := range map[string]string{
		"empty path":         "",
		"whitespace path":    "   ",
		"missing file":       filepath.Join(tmp, "does-not-exist.jsonl"),
		"directory as file":  dirAsPath,
		"path is a nil byte": "bad\x00path",
	} {
		t.Run(name, func(t *testing.T) {
			state := collect(t, col, path)
			if state.Tokens != nil {
				t.Errorf("unusable path must leave Tokens nil, got %+v", state.Tokens)
			}
			if got := col.LastBytesRead(); got != 0 {
				t.Errorf("unusable path must read 0 bytes, got %d", got)
			}
		})
	}
}

func TestCollectHandlesEmptyAndZeroValueFiles(t *testing.T) {
	col, _ := newTestCollector(t)

	t.Run("empty file", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "empty.jsonl")
		if err := os.WriteFile(path, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		state := collect(t, col, path)
		if state.Tokens != nil {
			t.Errorf("empty transcript must leave Tokens nil, got %+v", state.Tokens)
		}
	})

	t.Run("only blank lines", func(t *testing.T) {
		state := collect(t, col, writeTranscript(t, "\n", "   \n", "\n"))
		if state.Tokens != nil {
			t.Errorf("blank-only transcript must leave Tokens nil, got %+v", state.Tokens)
		}
	})
}

func TestCollectSkipsMalformedLinesAndKeepsValidOnes(t *testing.T) {
	col, _ := newTestCollector(t)
	path := writeTranscript(t,
		"not json at all\n",
		"[1,2,3]\n",                        // valid JSON, wrong shape
		`{"type":"assistant","broken`+"\n", // truncated JSON
		`{"type":"assistant","message":{"usage":"a string"}}`+"\n",                              // wrong field type
		`{"type":"assistant","message":{"usage":{"input_tokens":"x"}}}`+"\n",                    // non-numeric token
		`{"type":"assistant","message":{"usage":{"input_tokens":1e400}}}`+"\n",                  // out-of-range number
		`{"type":"assistant","message":{"usage":{"input_tokens":100,"output_tokens":50}}}`+"\n", // the one good line
		"\x00\x01\x02 binary garbage\n",
		`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"t1","name":"Bash","input":"not-an-object"}]}}`+"\n",
	)
	state := collect(t, col, path)

	// Exactly the single well-formed usage block is counted.
	if state.Tokens == nil || state.Tokens.Total != 150 {
		t.Errorf("Tokens = %+v, want Total=150 from the only valid line", state.Tokens)
	}
	if state.Tokens != nil && (state.Tokens.Input != 100 || state.Tokens.Output != 50) {
		t.Errorf("Input/Output = %d/%d, want 100/50", state.Tokens.Input, state.Tokens.Output)
	}
	// A tool_use whose input is not an object still registers (the name is valid) but
	// yields no target summary; it must not crash or produce garbage.
	if len(state.Tools) != 1 || state.Tools[0].Name != "Bash" {
		t.Errorf("tool_use with malformed input should still register by name, got %+v", state.Tools)
	} else if state.Tools[0].Target != "" {
		t.Errorf("malformed input must not produce a target summary, got %q", state.Tools[0].Target)
	}
}

// padding makes a transcript exceed the 4 KiB head-anchor window so that appends
// exercise the full-window prefix hash rather than a sub-window slice.
func padding(kb int) string {
	return strings.Repeat("x", kb*1024)
}

func TestCollectPartialTrailingLineIsNotCommitted(t *testing.T) {
	col, _ := newTestCollector(t)
	// A host may be mid-write: the last line has no newline yet.
	head := `{"type":"assistant","message":{"usage":{"input_tokens":10,"output_tokens":5},"content":[{"type":"text","text":"` + padding(8) + `"}]}}` + "\n"
	half := `{"type":"assistant","message":{"usage":{"input_tokens":999,"output_tokens":999}}}`
	path := writeTranscript(t, head, half)

	state1 := collect(t, col, path)
	if state1.Tokens == nil || state1.Tokens.Total != 15 {
		t.Fatalf("partial trailing line must not be counted yet: %+v", state1.Tokens)
	}

	// Host finishes the write; the same collector must now pick the line up exactly once,
	// reading only the newly completed bytes (incremental resume).
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString("\n"); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()

	state2 := collect(t, col, path)
	if state2.Tokens == nil || state2.Tokens.Total != 15+1998 {
		t.Errorf("completed line must be counted exactly once: %+v", state2.Tokens)
	}
	if got, want := col.LastBytesRead(), int64(len(half)+1); got != want {
		t.Errorf("resumed read should cover only the completed partial line, got %d want %d", got, want)
	}
}

func TestCollectSmallFileAppendResumesIncrementallyWithBoundedHeadAnchor(t *testing.T) {
	col, _ := newTestCollector(t)
	// Head anchors are bounded to [0, min(cursor.Offset, 4096)), so appending to
	// a small file preserves the anchor at the prior offset and resumes
	// incrementally without rescanning or double counting.
	line := `{"type":"assistant","message":{"usage":{"input_tokens":10,"output_tokens":5}}}` + "\n"
	path := writeTranscript(t, line, line)

	s1 := collect(t, col, path)
	if s1.Tokens == nil || s1.Tokens.Total != 30 {
		t.Fatalf("initial: %+v", s1.Tokens)
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(line); err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	_ = f.Close()

	s2 := collect(t, col, path)
	if s2.Tokens == nil || s2.Tokens.Total != 45 {
		t.Errorf("after small-file append (incremental resume): %+v, want Total=45", s2.Tokens)
	}
	if got := col.LastBytesRead(); got != int64(len(line)) {
		t.Errorf("small-file append should scan only the appended %d bytes, read %d", len(line), got)
	}
}

func TestCollectResumesOnlyFromValidatedCursor(t *testing.T) {
	head := `{"type":"assistant","message":{"usage":{"usage_ignore":true},"content":[{"type":"text","text":"` + padding(8) + `"}]}}` + "\n"
	valid := `{"type":"assistant","message":{"usage":{"input_tokens":10,"output_tokens":5}}}` + "\n"

	// seed writes head + 2 valid usage lines and returns the path and the byte offset
	// just after the first valid line (a legitimate, line-aligned resume point).
	seed := func(t *testing.T) (*transcript.Collector, *cache.FileCache, string, int) {
		t.Helper()
		col, fc := newTestCollector(t)
		path := writeTranscript(t, head, valid, valid)
		if st := collect(t, col, path); st.Tokens == nil || st.Tokens.Total != 30 {
			t.Fatalf("seed totals: %+v", st.Tokens)
		}
		// head contains no usage, so totals come only from the two valid lines.
		return col, fc, path, len(head) + len(valid)
	}

	t.Run("cursor corrupted in cache", func(t *testing.T) {
		col, fc, path, _ := seed(t)
		_ = collect(t, col, path) // seeds cursor at EOF
		// Overwrite the cached cursor with garbage -> full rescan, same totals.
		if err := fc.WriteAtomic("transcript", path, []byte("{{{not json")); err != nil {
			t.Fatal(err)
		}
		state := collect(t, col, path)
		if state.Tokens == nil || state.Tokens.Total != 30 {
			t.Errorf("corrupt cursor must trigger full rescan: %+v", state.Tokens)
		}
	})

	t.Run("cursor offset beyond file size", func(t *testing.T) {
		col, fc, path, _ := seed(t)
		_ = collect(t, col, path)
		// Simulate a cursor that points past EOF. Must not resume mid-air or panic.
		if err := fc.WriteAtomic("transcript", path, []byte(`{"inode":0,"offset":99999999,"prefixSha256":"x"}`)); err != nil {
			t.Fatal(err)
		}
		state := collect(t, col, path)
		if state.Tokens == nil || state.Tokens.Total != 30 {
			t.Errorf("out-of-range cursor must trigger full rescan: %+v", state.Tokens)
		}
	})

	t.Run("cursor offset not line-aligned", func(t *testing.T) {
		col, fc, path, aligned := seed(t)
		_ = collect(t, col, path)

		// Read back the real cursor (valid inode + prefix hash) and move Offset into the
		// middle of the second valid line; the byte before it is not '\n'.
		raw, _, ok := fc.Read("transcript", path)
		if !ok {
			t.Fatal("cursor not cached")
		}
		misaligned := strings.Replace(string(raw), `"offset":`+strconv.Itoa(len(head)+2*len(valid)), `"offset":`+strconv.Itoa(aligned+len(valid)/2), 1)
		if misaligned == string(raw) {
			t.Fatalf("could not craft misaligned cursor from %s", raw)
		}
		if err := fc.WriteAtomic("transcript", path, []byte(misaligned)); err != nil {
			t.Fatal(err)
		}
		state := collect(t, col, path)
		// The misaligned cursor must be rejected: the whole file is re-read, so the
		// running totals are rebuilt from scratch and end up exactly correct.
		// (If the alignment check were missing the collector would resume mid-line and
		// silently drop the rest of that line; totals would still look plausible, so
		// assert on the number of bytes actually scanned.)
		if got, want := col.LastBytesRead(), int64(len(head)+2*len(valid)); got != want {
			t.Errorf("misaligned cursor must be rejected and trigger a full rescan: read %d bytes, want %d", got, want)
		}
		if state.Tokens == nil || state.Tokens.Total != 30 {
			t.Errorf("after full rescan: %+v, want Total=30", state.Tokens)
		}
	})

	t.Run("rewound offset with stale tail anchor is rejected and rescanned", func(t *testing.T) {
		col, fc, path, aligned := seed(t)
		_ = collect(t, col, path)
		raw, _, ok := fc.Read("transcript", path)
		if !ok {
			t.Fatal("cursor not cached")
		}
		// Rewind only Offset while leaving the 256-byte tail window anchor for the
		// old EOF untouched: the collector must reject the tampered cursor and run
		// a full rescan rather than double-counting.
		rewound := strings.Replace(string(raw), `"offset":`+strconv.Itoa(len(head)+2*len(valid)), `"offset":`+strconv.Itoa(aligned), 1)
		if rewound == string(raw) {
			t.Fatalf("could not craft rewound cursor from %s", raw)
		}
		if err := fc.WriteAtomic("transcript", path, []byte(rewound)); err != nil {
			t.Fatal(err)
		}
		state := collect(t, col, path)
		if got, want := col.LastBytesRead(), int64(len(head)+2*len(valid)); got != want {
			t.Errorf("stale-anchor cursor must trigger full rescan: read %d want %d", got, want)
		}
		if state.Tokens == nil || state.Tokens.Total != 30 {
			t.Errorf("after full rescan: %+v, want Total=30", state.Tokens)
		}
	})

	t.Run("valid cursor snapshot with matching anchors resumes without rescanning", func(t *testing.T) {
		col, _, path, _ := seed(t)
		f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o600)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.WriteString(valid); err != nil {
			_ = f.Close()
			t.Fatal(err)
		}
		_ = f.Close()

		state := collect(t, col, path)
		if got, want := col.LastBytesRead(), int64(len(valid)); got != want {
			t.Errorf("matching cursor anchors must resume reading only the appended tail: read %d want %d", got, want)
		}
		if state.Tokens == nil || state.Tokens.Total != 45 {
			t.Errorf("resumed totals: %+v, want Total=45", state.Tokens)
		}
	})
}

func TestCollectHonorsContextCancellation(t *testing.T) {
	col, _ := newTestCollector(t)
	// Many lines so the scan loop has multiple ctx.Err() checkpoints.
	lines := make([]string, 0, 5000)
	for i := 0; i < 5000; i++ {
		lines = append(lines, `{"type":"assistant","message":{"usage":{"input_tokens":1,"output_tokens":1}}}`+"\n")
	}
	path := writeTranscript(t, lines...)

	ctx, cancel := context.WithCancel(context.Background())
	cancel() // already cancelled before Collect
	state := &hud.CanonicalState{HostID: "claude", Workspace: hud.WorkspaceInfo{TranscriptPath: path}}
	if err := col.Collect(ctx, state); err != nil {
		t.Fatalf("cancelled Collect must still return nil, got %v", err)
	}
	if got := col.LastBytesRead(); got != 0 {
		t.Errorf("pre-cancelled context must scan nothing, read %d bytes", got)
	}
}
