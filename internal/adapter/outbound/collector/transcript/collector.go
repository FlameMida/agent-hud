package transcript

import (
	"bufio"
	"context"
	json "encoding/json/v2"
	"io"
	"os"
	"strings"
	"sync/atomic"

	"github.com/FlameMida/agent-hud/internal/domain/hud"
	"github.com/FlameMida/agent-hud/internal/port"
)

const cacheBucketTranscript = "transcript"

// Collector incrementally parses JSONL transcripts using byte-offset cursors.
type Collector struct {
	cache         port.CacheStore
	lastBytesRead atomic.Int64
}

// NewCollector constructs a transcript Collector backed by CacheStore.
func NewCollector(cache port.CacheStore) *Collector {
	return &Collector{cache: cache}
}

// Name returns the collector name.
func (c *Collector) Name() string { return "transcript" }

// RequiredBy returns the segment IDs that rely on transcript telemetry.
func (c *Collector) RequiredBy() []string {
	return []string{"tokens", "speed", "cache", "duration", "tools", "agents", "tasks", "mcp", "session"}
}

// LastBytesRead reports the number of transcript bytes scanned during the most recent Collect call.
func (c *Collector) LastBytesRead() int64 {
	return c.lastBytesRead.Load()
}

// Collect scans only newly appended bytes of state.Workspace.TranscriptPath, resetting
// automatically when the transcript is truncated or rewritten (e.g. after /compact).
func (c *Collector) Collect(ctx context.Context, state *hud.CanonicalState) error {
	c.lastBytesRead.Store(0)
	if state == nil {
		return nil
	}
	path := strings.TrimSpace(state.Workspace.TranscriptPath)
	if path == "" {
		return nil
	}

	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer func() { _ = f.Close() }()

	fi, err := f.Stat()
	if err != nil || fi.IsDir() {
		return nil
	}
	fileSize := fi.Size()
	inode := fileInode(fi)
	prefixSHA, err := computePrefixSHA256(f, fileSize)
	if err != nil {
		return nil
	}

	// Load existing cursor and validate whether we can safely resume from Offset.
	cur := newEmptyCursor(inode, prefixSHA)
	startOffset := int64(0)
	if c.cache != nil {
		if raw, _, hit := c.cache.Read(cacheBucketTranscript, path); hit {
			var cached CursorState
			if json.Unmarshal(raw, &cached) == nil && canResumeCursor(cached, f, fileSize, inode, prefixSHA) {
				cur = cached
				startOffset = cached.Offset
			}
		}
	}

	if startOffset < fileSize {
		if _, err := f.Seek(startOffset, io.SeekStart); err != nil {
			return nil
		}
		reader := bufio.NewReaderSize(f, 64*1024)
		var scanned int64
		for {
			if ctx.Err() != nil {
				break
			}
			line, readErr := reader.ReadBytes('\n')
			if len(line) > 0 {
				scanned += int64(len(line))
				if line[len(line)-1] == '\n' {
					cur.applyLine(line)
					cur.Offset += int64(len(line))
				}
				// Trailing partial line without '\n' is intentionally NOT committed to Offset
				// so the next render pass reads the completed line cleanly.
			}
			if readErr != nil {
				break
			}
		}
		c.lastBytesRead.Store(scanned)
	}

	cur.Inode = inode
	cur.PrefixSHA256 = prefixSHA
	cur.applyToState(state, path)

	if c.cache != nil {
		if encoded, mErr := json.Marshal(cur); mErr == nil {
			_ = c.cache.WriteAtomic(cacheBucketTranscript, path, encoded)
		}
	}
	return nil
}
